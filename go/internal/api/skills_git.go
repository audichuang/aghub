package api

import (
	"errors"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/update"
)

func init() {
	handle("GET /skills/git/credential-status", credentialStatus)
	handle("POST /skills/git/scan", scanSource)
	handle("POST /skills/git/install", installScanned)
	handle("POST /skills/git/sync", syncScanned)
	handle("POST /skills/install", installFromSource)
}

var platform = map[string]string{"windows": "windows", "darwin": "macos", "linux": "linux"}

// credentialStatus says whether git's own helpers can answer for a URL without
// a prompt.
func credentialStatus(r *request) (any, error) {
	raw, ok := r.param("url")
	if !ok {
		return nil, statusError(http.StatusUnprocessableEntity)
	}
	url := git.NormalizeTFSCloneURL(raw)
	// The helper protocol is line based, and userinfo is a secret in a query.
	if strings.IndexFunc(url, unicode.IsControl) >= 0 {
		return nil, fail(http.StatusBadRequest, "INVALID_URL", "URL contains control characters")
	}
	parsed, ok := git.ParseWebURL(url)
	if ok && (parsed.Username != "" || parsed.Password != "") {
		return nil, fail(http.StatusBadRequest, "URL_HAS_CREDENTIALS", "URL must not embed credentials")
	}
	status := "missing"
	switch {
	case !git.SystemGitAvailable():
		status = "git_unavailable"
	case git.ProbeCredential(url):
		status = "available"
	}
	var host *string
	if ok && parsed.Host != "" {
		host = &parsed.Host
	}
	name, known := platform[runtime.GOOS]
	if !known {
		name = "other"
	}
	return struct {
		Status   string  `json:"status"`
		Platform string  `json:"platform"`
		Host     *string `json:"host"`
	}{status, name, host}, nil
}

// codeArchiveUnusable tells the client to forget the ZIP and ask for another.
const codeArchiveUnusable = "ARCHIVE_UNUSABLE"

// zipUnusable words why the uploaded ZIP would not do, which names no path but
// its own.
func (r *request) zipUnusable(why string) string {
	return "Cannot use this ZIP: " + strings.ReplaceAll(why, r.archive, "<file.zip>")
}

// repoFailure also says why the uploaded ZIP would not do.
func (r *request) repoFailure(err error) error {
	var fetch *update.FetchError
	if r.archive != "" && errors.As(err, &fetch) && !fetch.TooLarge {
		return fail(http.StatusBadRequest, codeArchiveUnusable, r.zipUnusable(fetch.Detail))
	}
	return repoFailure(err)
}

// repoFailure is a fetch failure of the routes that answer for one repository.
// The detail is dropped: it can name an internal path.
func repoFailure(err error) error {
	var fetch *update.FetchError
	switch {
	case errors.As(err, &fetch) && fetch.Auth:
		return fail(http.StatusBadRequest, "CLONE_FAILED", "Failed to access repository: authentication required")
	case errors.As(err, &fetch) && fetch.TooLarge:
		return fail(http.StatusBadRequest, "ROOT_SKILL_TOO_LARGE", "Root skill exceeds size bounds")
	}
	return fail(http.StatusBadRequest, "CLONE_FAILED", "Failed to access repository")
}

// goneOrPrivate asks the web server what git's words no longer say: a
// repository that is missing or private refuses to list its refs to a request
// without a token, one with only a wrong branch does not.
func goneOrPrivate(url string) bool {
	answer, err := git.Probe(http.MethodGet, strings.TrimSuffix(url, "/")+"/info/refs?service=git-upload-pack", "")
	return err == nil && (answer.Status == http.StatusUnauthorized || answer.Status == http.StatusNotFound)
}

// scanToken is the credential of a scan, in order: forwarded, the named one, the
// prior session's, the stored one. blocked is set, and the scan is anonymous,
// when the keyring could not be asked for that last one.
func (r *request) scanToken(url string, credentialID *string, prior *pinnedSession) (token string, blocked bool, err error) {
	if t, ok := forwardedFor(r.gitTokens(), url, true); ok {
		return t, false, nil
	}
	if credentialID != nil {
		b, err := r.server.creds.read()
		if err != nil {
			return "", false, credentialFailure(err)
		}
		i := slices.IndexFunc(b.Credentials, func(c credential) bool { return c.ID == *credentialID })
		if i < 0 {
			return "", false, errNoCredential
		}
		if o, _ := originOf(url); o != (origin{"https", "github.com", "443"}) {
			return "", false, fail(http.StatusBadRequest, "INVALID_GITHUB_CREDENTIAL_URL",
				"GitHub credentials can only be used with github.com HTTPS URLs")
		}
		return b.Credentials[i].Token, false, nil
	}
	if prior != nil && prior.token != "" {
		if !originsMatch(url, prior.url) {
			return "", false, fail(http.StatusBadRequest, "SESSION_CREDENTIAL_HOST_MISMATCH",
				"Session credential cannot be reused for a different host")
		}
		return prior.token, false, nil
	}
	b, err := r.server.creds.read()
	var failure *storeError
	switch {
	case errors.As(err, &failure) && failure.unavailable:
		// A public source needs no token.
		return "", true, nil
	case err != nil:
		return "", false, credentialFailure(err)
	}
	t, _ := b.token(url, update.CredentialHost(url))
	return t, false, nil
}

type scannedSkill struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Author      *string `json:"author"`
	Version     *string `json:"version"`
	Path        string  `json:"path"`
}

func scanSource(r *request) (any, error) {
	body, err := r.decode(object("GitScanRequest", field("url", jsonString), field("credential_id", optString),
		field("branch", optString), field("session_id", optString)))
	if err != nil {
		return nil, err
	}
	url := git.NormalizeTFSCloneURL(str(body, "url"))
	old := str(body, "session_id")
	var prior *pinnedSession
	if strPtr(body, "session_id") != nil {
		prior = r.server.sessions.active(old)
	}
	var token string
	var blocked bool
	if r.archive == "" {
		if token, blocked, err = r.scanToken(url, strPtr(body, "credential_id"), prior); err != nil {
			return nil, err
		}
	}
	// The keyring is named only once the source asks for a credential.
	failed := func(err error, otherwise error) error {
		var fetch *update.FetchError
		if !errors.As(err, &fetch) {
			return otherwise
		}
		if blocked && fetch.Auth {
			return errKeychain
		}
		if token == "" && r.archive == "" && (fetch.Auth || fetch.Blocked == nil && goneOrPrivate(url)) {
			r.note.refusedWithoutToken()
		}
		return otherwise
	}
	branch := strPtr(body, "branch")
	sr := update.SourceRef{Source: url}
	if branch != nil {
		sr.Ref, sr.HasRef = *branch, true
	}
	deps := r.updateDeps(nil, nil)
	repo := deps.NewRepository()
	stored := false
	defer func() {
		if !stored {
			repo.Close()
		}
	}()
	pinned, err := repo.Resolve(sr, token)
	if err != nil {
		return nil, failed(err, r.repoFailure(err))
	}
	catalog, err := repo.Catalog(pinned)
	if err != nil {
		return nil, failed(err, r.repoFailure(err))
	}
	current := repo.ImportRef(pinned)
	var branches []string
	if prior != nil {
		branches = prior.branches // no extra request on a branch switch
	} else if r.archive != "" {
		// A ZIP holds one branch.
	} else if branches, err = repo.Branches(update.SourceRef{Source: url}, token); err != nil {
		reason := "NETWORK"
		var fetch *update.FetchError
		if errors.As(err, &fetch) {
			switch {
			case fetch.Auth:
				reason = "AUTH"
			default:
				reason = git.RedactSourceCredentials(fetch.Detail)
			}
		}
		return nil, failed(err, fail(http.StatusBadRequest, "BRANCHES_ERROR", "Failed to list remote branches: "+reason))
	}
	if branches == nil {
		branches = []string{}
	}
	id := uuid()
	r.server.sessions.put(old, id, &pinnedSession{repo: repo, pinned: pinned, created: time.Now(), url: url,
		token: token, branches: branches, current: current, branch: branch})
	stored = true
	found := []scannedSkill{}
	for _, s := range catalog {
		found = append(found, scannedSkill{s.Name, s.Description, s.Author, s.Version, s.Folder})
	}
	return struct {
		SessionID     string         `json:"session_id"`
		Skills        []scannedSkill `json:"skills"`
		Branches      []string       `json:"branches"`
		CurrentBranch string         `json:"current_branch"`
	}{id, found, branches, current}, nil
}

var errNoSession = fail(http.StatusNotFound, "SESSION_NOT_FOUND", "Session not found or expired")

// withSession runs f on the claimed session: a success consumes it, a failure
// puts it back for another try.
func (r *request) withSession(id string, f func(*pinnedSession) (any, error)) (any, error) {
	s, ok := r.server.sessions.claim(id)
	if !ok {
		return nil, errNoSession
	}
	s.repo.Observe = r.note.observe
	s.repo.ForgetFailures() // the scan's, or those of a try before
	done := false
	defer func() {
		if done {
			s.repo.Close()
		} else {
			r.server.sessions.restore(id, s)
		}
	}()
	if r.archive != "" {
		// The install the network stopped goes on from the ZIP.
		sr := update.SourceRef{Source: s.url}
		if s.branch != nil {
			sr.Ref, sr.HasRef = *s.branch, true
		}
		repo := r.updateDeps(nil, nil).NewRepository()
		pinned, err := repo.Resolve(sr, "")
		if err != nil {
			repo.Close()
			return nil, r.repoFailure(err)
		}
		s.repo.Close()
		s.repo, s.pinned = repo, pinned
	}
	out, err := f(s)
	if errors.Is(err, errKeepScan) {
		return out, nil
	}
	done = err == nil
	return out, err
}

// errKeepScan answers a request normally and keeps its session: a skill refused
// for its content can only be installed anyway, as it was seen, out of the same
// scan.
var errKeepScan = errors.New("keep the scan")

type installRow struct {
	Name    string  `json:"name"`
	Agent   string  `json:"agent"`
	Success bool    `json:"success"`
	Error   *string `json:"error"`
	Code    string  `json:"code,omitempty"` // of refused content only
	refusal
}

// installRows also logs the failed rows: HTTP 200 does not say they installed.
func (r *request) installRows(operation string, rows []update.InstallRow) []installRow {
	out := []installRow{}
	for _, v := range rows {
		row := installRow{Name: v.Name, Agent: v.Agent, Success: v.Error == ""}
		if v.Error != "" {
			row.Error = &v.Error
			if v.Refused != nil {
				_, body := errorReply(v.Refused)
				row.Code, row.refusal = body.Code, body.refusal
			}
			r.server.log.Warnf("skill install failed: operation=%s skill=%q agent=%q reason=%q", operation, v.Name, v.Agent, v.Error)
		}
		out = append(out, row)
	}
	return out
}

func installFailure(err error) string {
	if errors.Is(err, update.ErrInvalidSkillPath) {
		return "skill_path must be a relative path inside the fetched repository"
	}
	_, body := errorReply(err)
	return body.Error
}

var stringList = &jsonc.Type{Kind: jsonc.List, Elem: jsonString}

const badInstallPath = "skill_path must be a relative path inside the cloned repository"

type resultsReply struct {
	Results []installRow `json:"results"`
}

func installScanned(r *request) (any, error) {
	body, err := r.decode(object("GitInstallRequest", field("session_id", jsonString), field("skill_paths", stringList),
		field("agents", stringList), field("scope", jsonString), field("project_root", optString),
		field("accept_findings", optBool), judgedField))
	if err != nil {
		return nil, err
	}
	return r.withSession(str(body, "session_id"), func(s *pinnedSession) (any, error) {
		scope, err := writeScope(str(body, "scope"), strPtr(body, "project_root"))
		if err != nil {
			return nil, err
		}
		paths := strList(body, "skill_paths")
		plan, cohort, err := update.PlanClaimInstall(update.ClaimInstall{URL: s.url, Scope: scope,
			RequestedBranch: s.branch, CurrentBranch: s.current, SkillPaths: paths})
		switch {
		case errors.Is(err, update.ErrCohortMismatch):
			return nil, fail(http.StatusBadRequest, codeSourceMismatch, "This source is already installed in this scope from '"+
				cohort+"'; nothing was written. Re-scan with branch '"+cohort+"' to install from it")
		case errors.Is(err, update.ErrInstallPath):
			return nil, fail(http.StatusBadRequest, "SKILL_PATH_INVALID", badInstallPath)
		case err != nil:
			return nil, fail(http.StatusBadRequest, "INVALID_SKILL_SOURCE", git.RedactSourceCredentials(err.Error()))
		}
		deadline := time.Now().Add(installTimeout)
		s.repo.Until(deadline)
		defer s.repo.Until(time.Time{})
		tree, err := s.repo.FetchSkills(s.pinned, plan.Folders())
		if err != nil {
			return nil, late(deadline, "Skills installation", r.repoFailure(err))
		}
		defer tree.Remove()
		plan.Tree = tree
		agents, err := update.ParseAgents(strList(body, "agents"))
		var rejected *update.AgentRejection
		if errors.As(err, &rejected) {
			// A handled request consumes the session all the same.
			return resultsReply{r.installRows("skills/git/install", rejected.Rows(paths))}, nil
		}
		m, _ := r.writer(scope)
		m = consent(m, body, "", "accept_findings")
		// A refusal of the content has to show even when no agent asks for a link.
		linked := len(agents.IDs) > 0
		if !linked {
			agents.IDs = []string{""}
		}
		rows := plan.Install(m, agents, installFailure)
		refused := func(row update.InstallRow) bool { return row.Refused != nil }
		if !linked {
			rows = slices.DeleteFunc(rows, func(row update.InstallRow) bool { return !refused(row) })
		}
		reply := resultsReply{r.installRows("skills/git/install", rows)}
		if slices.ContainsFunc(rows, refused) {
			return reply, errKeepScan
		}
		return reply, nil
	})
}

func syncScanned(r *request) (any, error) {
	body, err := r.decode(object("GitSyncRequest", field("session_id", jsonString), field("name", jsonString),
		field("scope", jsonString), field("project_root", optString), field("skill_path", jsonString),
		field("source_paths", stringList), field("overwrite_edits", optBool), field("accept_findings", optBool), judgedField))
	if err != nil {
		return nil, err
	}
	name, skillPath := str(body, "name"), str(body, "skill_path")
	return r.withSession(str(body, "session_id"), func(s *pinnedSession) (any, error) {
		folder, ok := update.FolderOf(skillPath)
		if !ok {
			return nil, fail(http.StatusBadRequest, "SKILL_PATH_INVALID", badInstallPath)
		}
		scope, err := writeScope(str(body, "scope"), strPtr(body, "project_root"))
		if err != nil {
			return nil, err
		}
		// Read before the fetch: an entry that appears or moves meanwhile is
		// refused.
		expected := update.CaptureCoordinates(name, scope)
		deadline := time.Now().Add(installTimeout)
		s.repo.Until(deadline)
		defer s.repo.Until(time.Time{})
		tree, err := s.repo.FetchSkills(s.pinned, []update.Folder{{Path: folder}})
		if err != nil {
			return nil, late(deadline, "Skills sync", r.repoFailure(err))
		}
		defer tree.Remove()
		missing := fail(http.StatusNotFound, codePathNotFound,
			"Skill path '"+skillPath+"' not found in cloned repository")
		if !tree.HasSkill(skillPath) {
			return nil, missing
		}
		if !isLocked(name, scope.ProjectRoot) {
			return nil, fail(http.StatusNotFound, codeEntryNotFound, "Skill '"+name+"' is not present in the lock")
		}
		m, scan := r.writer(scope)
		m = consent(m, body, "overwrite_edits", "accept_findings")
		deps := r.updateDeps(func(source string) string {
			if update.CredentialHost(source) != update.CredentialHost(s.url) {
				return ""
			}
			return s.token
		}, nil)
		_, hash, err := deps.ResyncFetched(m, tree, name, s.url, skillPath, expected, scan)
		var resync *skills.ResyncError
		switch {
		case errors.Is(err, update.ErrInvalidSkillPath):
			return nil, missing
		case errors.Is(err, update.ErrSourceAppeared):
			return nil, fail(http.StatusConflict, skills.CodeSourceChanged, "Skill '"+name+
				"' appeared in the lock while this sync was fetching; nothing was written. Re-run to sync the current entry")
		case errors.Is(err, update.ErrSourceMismatch):
			return nil, fail(http.StatusBadRequest, codeSourceMismatch, "The scanned source or skill path does not match what '"+
				name+"' is locked to; nothing was written. Re-scan the skill's own source")
		case errors.As(err, &resync):
			status, message := resyncFailure(resync)
			switch resync.Code {
			case codeNotInstalled:
				message = "Skill '" + name + "' is locked but no installed copy was found"
			case skills.CodeRenamedInSource:
				message = skills.RenamedMessage(name, resync.NewName)
			}
			return nil, &apiError{status, errorBody{Error: message, Code: resync.Code, refusal: refusalOf(err)}}
		case err != nil:
			return nil, err
		}
		return struct {
			Success     bool   `json:"success"`
			Name        string `json:"name"`
			UpdatedHash string `json:"updated_hash"`
		}{true, name, hash}, nil
	})
}

func isLocked(name, root string) bool {
	var ok bool
	if root == "" {
		_, ok = lock.ReadGlobal().Skills[name]
	} else {
		_, ok = lock.ReadLocal(root).Skills[name]
	}
	return ok
}

type installReply struct {
	Success bool         `json:"success"`
	Agents  []installRow `json:"agents"`
}

// installFromSource is the one-call install: scan, pick by name and install.
func installFromSource(r *request) (any, error) {
	body, err := r.decode(object("InstallSkillRequest", field("source", jsonString), field("agents", stringList),
		field("skills", stringList), field("scope", jsonString), field("project_path", optString),
		field("install_all", optBool), field("accept_findings", optBool), judgedField))
	if err != nil {
		return nil, err
	}
	source := str(body, "source")
	auth := r.sourceAuth()
	if r.archive == "" && auth.blocked(source) {
		return nil, errKeychain
	}
	token := auth.token(source)
	scope, err := writeScope(str(body, "scope"), strPtr(body, "project_path"))
	if err != nil {
		return nil, err
	}
	agents, err := update.ParseAgents(strList(body, "agents"))
	var rejected *update.AgentRejection
	if errors.As(err, &rejected) {
		return installReply{false, r.installRows("skills/install", rejected.Rows([]string{""}))}, nil
	}
	if _, err := git.ResolveRemoteSource(source); err != nil {
		return nil, fail(http.StatusBadRequest, "INVALID_SKILL_SOURCE", git.RedactSourceCredentials(err.Error()))
	}
	all := boolPtr(body, "install_all")
	deps := r.updateDeps(func(string) string { return token }, nil)
	deadline := time.Now().Add(installTimeout)
	open := deps.NewRepository
	deps.NewRepository = func() *update.Repository {
		repo := open()
		repo.Until(deadline)
		return repo
	}
	plan, err := deps.FetchCatalogInstall(source, scope, strList(body, "skills"), all != nil && *all)
	var missing *skill.SkillsNotFoundError
	switch {
	case errors.As(err, &missing):
		return nil, fail(http.StatusNotFound, "SKILLS_NOT_FOUND", missing.Error())
	case errors.Is(err, skill.ErrNoSkillsFound):
		return nil, fail(http.StatusNotFound, "SKILLS_NOT_FOUND", "No skills found in source repository")
	case err != nil:
		return nil, late(deadline, "Skills installation", r.repoFailure(err))
	}
	defer plan.Tree.Remove()
	m, _ := r.writer(scope)
	m = consent(m, body, "", "accept_findings")
	rows := r.installRows("skills/install", plan.Install(m, agents, installFailure))
	success := len(rows) > 0 && !slices.ContainsFunc(rows, func(v installRow) bool { return !v.Success })
	return installReply{success, rows}, nil
}
