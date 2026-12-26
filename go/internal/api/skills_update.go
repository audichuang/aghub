package api

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/update"
)

func init() {
	handle("GET /skills/check-updates", checkUpdates)
	handle("POST /skills/apply-update", applyUpdate)
	handle("POST /skills/apply-updates", applyUpdates)
	handle("POST /skills/accept-rename", acceptRename)
}

const (
	maxBatchNames       = 256
	codeSourceViewStale = "SKILL_SOURCE_VIEW_STALE"
	codeSourceMismatch  = "SKILL_SOURCE_MISMATCH"
	codePathNotFound    = "SKILL_PATH_NOT_FOUND"
	codeEntryNotFound   = "SKILL_LOCK_ENTRY_NOT_FOUND"
	codeNotInstalled    = "SKILL_NOT_INSTALLED"
	codeFetchFailed     = "SOURCE_FETCH_FAILED"
)

type checkRow struct {
	Name               string `json:"name"`
	Scope              string `json:"scope"`
	Status             string `json:"status"`
	Current            string `json:"current,omitempty"`
	Available          string `json:"available,omitempty"`
	UpstreamCommitTime string `json:"upstreamCommitTime,omitempty"`
	NewName            string `json:"newName,omitempty"`
	Reason             string `json:"reason,omitempty"`
	JudgedCommit       string `json:"judgedCommit,omitempty"`
	Edited             bool   `json:"edited,omitempty"` // an update would replace the user's edits
}

type healError struct {
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

type checkReply struct {
	Results   []checkRow `json:"results"`
	HealError *healError `json:"healError,omitempty"`
}

func healFailure(err error) *healError {
	code := model.CodeIO
	var held *lock.Error
	var known *model.Error
	switch {
	case errors.As(err, &held) && held.Kind == lock.KindWouldBlock:
		code = model.CodeMutationLockBusy
	case errors.As(err, &known):
		code = known.Code
	}
	return &healError{code, code == model.CodeMutationLockBusy}
}

// checkUpdates reads the locks fail-open, unlike the CLI: a broken one is an
// empty one.
func checkUpdates(r *request) (any, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	offline := r.flag("offline")
	auth := r.sourceAuth()
	deps := r.updateDeps(auth.token, auth.blocked)

	var entries []update.Entry
	var global, project update.Identities
	if s.all || s.root == "" {
		entries, global = deps.GlobalEntries(offline, lock.ReadGlobal())
	}
	if s.root != "" {
		l := lock.ReadLocal(s.root)
		project = update.ProjectIdentities(l)
		entries = append(entries, deps.ProjectEntries(offline, s.root, l)...)
	}
	// Go only: a ZIP holds one source at one ref, so only its skills can be
	// judged by it.
	if r.archive != "" {
		source, _ := r.param("source")
		ref, _ := r.param("git_ref")
		entries = slices.DeleteFunc(entries, func(e update.Entry) bool { return !e.From(source, ref) })
	}
	results := deps.Check(entries, offline)
	out := checkReply{Results: []checkRow{}}
	// A failed heal must not discard the computed results.
	if err := update.Heal(results, global, project, s.root); err != nil {
		r.server.log.Warnf("check-updates: auto-heal failed: %v", err)
		out.HealError = healFailure(err)
	}
	slices.SortStableFunc(results, func(a, b update.Result) int {
		return cmp.Or(strings.Compare(a.Scope, b.Scope), strings.Compare(a.Name, b.Name))
	})
	for _, v := range results {
		out.Results = append(out.Results, checkRow{v.Name, v.Scope, v.Status, v.Current, v.Available,
			v.UpstreamCommitTime, v.NewName, v.Reason, v.JudgedCommit, v.Edited})
	}
	return out, nil
}

// writer is what a fetched-content write in scope needs, and the scan of what
// every managed agent holds, which it repeats under the mutation lock.
func (r *request) writer(scope model.WriteScope) (skills.Mutation, func() []skills.Holder) {
	log := r.server.log
	kind := model.GlobalOnly
	if scope.ProjectRoot != "" {
		kind = model.ProjectOnly
	}
	scan := func() []skills.Holder {
		var out []skills.Holder
		for _, a := range load.Managed(kind, scope.ProjectRoot, log) {
			out = append(out, skills.Holder{Agent: a.Agent, Skills: a.Skills})
		}
		return out
	}
	return skills.Mutation{Scope: scope, Log: log, Probe: func(model.AgentType) {}}, scan
}

// judgedField is the content the yes of a body is about: refusal.Judged.
var judgedField = field("judged", &jsonc.Type{Kind: jsonc.Map, Optional: true, Elem: jsonString})

// consent is m with what the body says yes to. Its fields are this build's own;
// without the first two edits are kept and content with warning signs is refused,
// and without judged a yes is to whatever is there now.
func consent(m skills.Mutation, body *jsonc.Object, overwriteEdits, acceptFindings string) skills.Mutation {
	yes := func(name string) bool {
		v := boolPtr(body, name)
		return v != nil && *v
	}
	m.OverwriteEdits, m.AcceptFindings = yes(overwriteEdits), yes(acceptFindings)
	m.Judged = stringMap(body, "judged")
	return m
}

// stringMap is a map member, nil when absent or null.
func stringMap(body *jsonc.Object, name string) map[string]string {
	v, _ := body.Get(name)
	o, ok := v.(*jsonc.Object)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for key, value := range o.All() {
		out[key], _ = value.(string)
	}
	return out
}

// writeScope is the scope of a write named in a body.
func writeScope(name string, root *string) (model.WriteScope, error) {
	dir, err := writeRoot(name, root)
	return model.WriteScope{ProjectRoot: dir}, err
}

type appliedRow struct {
	Success     bool     `json:"success"`
	Name        string   `json:"name"`
	Scope       string   `json:"scope"`
	UpdatedHash *string  `json:"updatedHash"`
	Paths       []string `json:"paths"`
	Error       *string  `json:"error"`
	Code        string   `json:"code,omitempty"`
	refusal
}

func refusedRow(name, scope, message, code string) appliedRow {
	return appliedRow{Name: name, Scope: scope, Paths: []string{}, Error: &message, Code: code}
}

// resyncFailure is what the API says for a failed resync: core's words can
// carry absolute paths.
func resyncFailure(err *skills.ResyncError) (int, string) {
	switch err.Code {
	case model.CodeMutationLockBusy:
		return http.StatusConflict, "Another aghub process is mutating skills; retry shortly"
	case skills.CodeSourceChanged:
		return http.StatusConflict, "The skill's source changed since it was checked or while it was fetching; nothing was written. Check for updates again, then retry"
	case codeNotInstalled:
		return http.StatusNotFound, "Skill is locked but no installed copy was found"
	case skills.CodeContentChanged:
		return http.StatusConflict, "The skill's content is no longer what was checked and shown, so nothing of it was written. Look at it again first"
	case skills.CodeLocallyEdited:
		if err.Uncompared != "" {
			return http.StatusConflict, "This skill could not be compared with what was installed (" + err.Uncompared +
				"), so it may hold edits of yours: it was kept and nothing was written. Updating it anyway replaces it"
		}
		return http.StatusConflict, "You edited this skill since it was installed, so it was kept and nothing was written. Updating it anyway replaces your edits"
	case skills.CodeRenamedInSource:
		return http.StatusBadRequest, "Source skill was renamed"
	case "SKILL_PARSE_FAILED":
		return http.StatusBadRequest, "The fetched skill's SKILL.md could not be used: it is missing, malformed, or not a regular file (a symbolic link is refused); nothing was written"
	case "SKILL_UPDATE_CONFLICT":
		return http.StatusConflict, "The update was refused because a separate installed copy differs from its Master. Both copies were kept; compare them before consolidating."
	case "SKILL_TARGET_OUT_OF_TREE":
		return http.StatusBadRequest, "Refusing to sync out-of-tree target"
	case "SKILL_LOCK_ERROR":
		return http.StatusInternalServerError, "Failed to update skill lock after sync"
	}
	return http.StatusInternalServerError, "Failed to sync skill"
}

func fetchText(err *update.FetchError) string {
	if err.Auth {
		return "Authentication failed while fetching source"
	}
	// The detail can name an internal temp path.
	return "Failed to fetch source repository"
}

// appliedOutcome words one locked skill's refresh.
func (r *request) appliedOutcome(v update.Applied, scope, label string) appliedRow {
	if v.Err == nil {
		paths := append([]string{}, v.Paths...)
		return appliedRow{Success: true, Name: v.Name, Scope: scope, UpdatedHash: &v.Hash, Paths: paths}
	}
	var fetch *update.FetchError
	var resync *skills.ResyncError
	var refused *skills.FindingsError
	message, code := "Failed to sync skill", model.CodeIO
	switch {
	case errors.As(v.Err, &refused):
		message, code = refused.Error(), refused.Code()
	case r.archive != "" && errors.As(v.Err, &fetch):
		message, code = r.zipUnusable(fetch.Detail), codeArchiveUnusable
	case r.archive != "" && errors.Is(v.Err, update.ErrSkillNotFound):
		message, code = r.zipUnusable("it does not have the locked skill's folder"), codeArchiveUnusable
	case errors.Is(v.Err, update.ErrCredentialsUnavailable):
		message, code = "Credential backend unavailable", model.CodeKeychainUnavailable
	case errors.Is(v.Err, update.ErrEntryNotFound):
		message, code = "Skill is not in "+label+" lock", codeEntryNotFound
	case errors.Is(v.Err, update.ErrMissingSkillPath):
		message, code = "Locked skill has no skillPath", codePathNotFound
	case errors.Is(v.Err, update.ErrAmbiguousHost):
		message, code = "Skill source host is unknown; reinstall it from the real URL", codeFetchFailed
	case errors.Is(v.Err, update.ErrNotInstalled):
		message, code = "Skill is locked but no installed copy was found", codeNotInstalled
	case errors.Is(v.Err, update.ErrInvalidSkillPath):
		message, code = "Locked skillPath is not a valid skill folder", codePathNotFound
	case errors.Is(v.Err, update.ErrSkillNotFound):
		message, code = "Locked skillPath was not found in fetched source", codePathNotFound
	case errors.Is(v.Err, update.ErrSourceGroup), errors.Is(v.Err, update.ErrSourceMismatch):
		message, code = "Skill source changed; refresh Sources and retry", codeSourceViewStale
	case errors.As(v.Err, &fetch):
		message, code = fetchText(fetch), codeFetchFailed
	case errors.As(v.Err, &resync):
		code = resync.Code
		if code == skills.CodeRenamedInSource {
			message = skills.RenamedMessage(v.Name, resync.NewName)
		} else {
			_, message = resyncFailure(resync)
		}
	}
	// A failed row is still HTTP 200, so only the log tells it from a write.
	r.server.log.Warnf("apply-update failed: skill=%s code=%s error=%s", strconv.Quote(v.Name), code, message)
	row := refusedRow(v.Name, scope, message, code)
	row.refusal = refusalOf(v.Err)
	return row
}

func applyUpdate(r *request) (any, error) {
	body, err := r.decode(defaulted("ApplySkillUpdateRequest", field("name", jsonString), field("scope", jsonString),
		field("projectRoot", optString), field("confirm", optBool), field("judgedCommit", optString),
		field("overwriteEdits", optBool), field("acceptFindings", optBool), judgedField))
	if err != nil {
		return nil, err
	}
	name, label := str(body, "name"), str(body, "scope")
	if confirm := boolPtr(body, "confirm"); confirm == nil || !*confirm {
		return refusedRow(name, label, "confirm=true is required to overwrite installed skill files", ""), nil
	}
	auth := r.sourceAuth()
	scope, err := writeScope(label, strPtr(body, "projectRoot"))
	if err != nil {
		_, e := errorReply(err)
		return refusedRow(name, label, e.Error, e.Code), nil
	}
	judged := map[string]string{}
	if commit := strPtr(body, "judgedCommit"); commit != nil {
		judged[name] = *commit
	}
	m, scan := r.writer(scope)
	m = consent(m, body, "overwriteEdits", "acceptFindings")
	v := r.updateDeps(auth.token, auth.blocked).ApplyLocked(m, []string{name}, judged, scan)[0]
	// Unlike a batch row, one skill's request fails as a whole.
	if errors.Is(v.Err, update.ErrCredentialsUnavailable) {
		return nil, errKeychain
	}
	return r.appliedOutcome(v, label, scope.Kind().Label()), nil
}

func applyUpdates(r *request) (any, error) {
	body, err := r.decode(defaulted("ApplySkillUpdatesRequest", field("source", jsonString),
		field("names", &jsonc.Type{Kind: jsonc.List, Elem: jsonString}), field("scope", jsonString),
		field("projectRoot", optString), field("confirm", optBool),
		field("judgedCommits", &jsonc.Type{Kind: jsonc.Map, Optional: true, Elem: jsonString}),
		field("overwriteEdits", optBool), field("acceptFindings", optBool), judgedField))
	if err != nil {
		return nil, err
	}
	auth := r.sourceAuth()
	if confirm := boolPtr(body, "confirm"); confirm == nil || !*confirm {
		return nil, invalidParam("confirm=true is required to overwrite installed skill files")
	}
	names := strList(body, "names")
	if len(names) > maxBatchNames {
		return nil, invalidParam("names must not exceed " + strconv.Itoa(maxBatchNames) + " per batch")
	}
	label := str(body, "scope")
	scope, err := writeScope(label, strPtr(body, "projectRoot"))
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, invalidParam("scope must be global or project, with a non-empty names list")
	}
	judged := stringMap(body, "judgedCommits")
	group := str(body, "source")
	// A ZIP holds one ref: the skills that follow another are not its to write.
	if r.archive != "" {
		ref, _ := r.param("git_ref")
		names = slices.DeleteFunc(names, func(name string) bool {
			c := update.CaptureCoordinates(name, scope)
			return c != nil && !c.Follows(ref)
		})
	}
	m, scan := r.writer(scope)
	m = consent(m, body, "overwriteEdits", "acceptFindings")
	out := []appliedRow{}
	for _, v := range r.updateDeps(auth.token, auth.blocked).ApplyLockedFrom(m, &group, names, judged, scan) {
		out = append(out, r.appliedOutcome(v, label, scope.Kind().Label()))
	}
	return struct {
		Results []appliedRow `json:"results"`
	}{out}, nil
}

type renameReply struct {
	Success       bool     `json:"success"`
	OldName       string   `json:"oldName"`
	NewName       string   `json:"newName"`
	Scope         string   `json:"scope"`
	InstalledHash string   `json:"installedHash,omitempty"`
	Paths         []string `json:"paths"`
	Error         *string  `json:"error,omitempty"`
	Code          string   `json:"code,omitempty"`
	refusal
}

func acceptRename(r *request) (any, error) {
	body, err := r.decode(object("AcceptRenameRequest", field("oldName", jsonString), field("newName", jsonString),
		field("scope", jsonString), field("projectRoot", optString), field("confirm", optBool),
		field("overwriteEdits", optBool), field("acceptFindings", optBool), judgedField))
	if err != nil {
		return nil, err
	}
	out := renameReply{OldName: str(body, "oldName"), NewName: str(body, "newName"), Scope: str(body, "scope"), Paths: []string{}}
	refuse := func(message, code string) (any, error) {
		out.Error, out.Code = &message, code
		return out, nil
	}
	auth := r.sourceAuth()
	if confirm := boolPtr(body, "confirm"); confirm == nil || !*confirm {
		return refuse("confirm=true is required to accept a skill rename", "")
	}
	scope, err := writeScope(out.Scope, strPtr(body, "projectRoot"))
	if err != nil {
		_, e := errorReply(err)
		return refuse(e.Error, "")
	}
	m, scan := r.writer(scope)
	m = consent(m, body, "overwriteEdits", "acceptFindings")
	hash, paths, err := r.updateDeps(auth.token, auth.blocked).Rename(m, out.OldName, out.NewName, nil, scan)
	var fetch *update.FetchError
	var refused *skills.RenameError
	switch {
	case errors.Is(err, update.ErrCredentialsUnavailable):
		return nil, errKeychain
	case errors.As(err, &fetch) && r.archive != "":
		return refuse(r.zipUnusable(fetch.Detail), codeArchiveUnusable)
	case errors.As(err, &fetch):
		return refuse(fetchText(fetch), codeFetchFailed)
	case errors.Is(err, update.ErrCatalogScan):
		return refuse(err.Error(), codePathNotFound)
	case errors.Is(err, update.ErrNewNotFound):
		return refuse("New skill name was not found in the fetched source", codePathNotFound)
	case errors.As(err, &refused):
		out.refusal = refusalOf(err)
		return refuse(refused.Message, refused.Code)
	case err != nil:
		_, e := errorReply(err)
		out.refusal = e.refusal
		return refuse(e.Error, e.Code)
	}
	out.Success, out.InstalledHash = true, hash
	out.Paths = append(out.Paths, paths...)
	return out, nil
}
