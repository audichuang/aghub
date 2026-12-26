package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/update"
)

func init() {
	handle("GET /skills/sources", listSources)
	handle("GET /skills/sources/diff", diffSource)
}

// scopesFor are the scopes s reads, the global one first.
func (s scope) scopesFor() []model.WriteScope {
	var out []model.WriteScope
	if s.all || s.root == "" {
		out = append(out, model.WriteScope{})
	}
	if s.root != "" {
		out = append(out, model.WriteScope{ProjectRoot: s.root})
	}
	return out
}

type sourceSummary struct {
	Source     string `json:"source"`
	SourceURL  string `json:"sourceUrl"`
	SourceType string `json:"sourceType"`
	Scope      string `json:"scope"`
	SkillCount int    `json:"skillCount"`
	// Neither is computed; the fields are part of the shipped shape.
	IsPrivate        bool   `json:"isPrivate"`
	CredentialStatus string `json:"credentialStatus"`
}

func listSources(r *request) (any, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	out := []sourceSummary{}
	for _, v := range update.ListSources(s.scopesFor()) {
		// A recorded user:token@ must not leave the process.
		out = append(out, sourceSummary{git.StripSourceCredentials(v.Source), git.StripSourceCredentials(v.SourceURL),
			v.SourceType, v.Scope, v.SkillCount, false, "notRequired"})
	}
	return struct {
		Sources []sourceSummary `json:"sources"`
	}{out}, nil
}

type sourceSkill struct {
	Name               string   `json:"name"`
	SkillPath          string   `json:"skillPath"`
	Description        string   `json:"description,omitempty"`
	Version            *string  `json:"version,omitempty"`
	Author             *string  `json:"author,omitempty"`
	State              string   `json:"state"`
	PreviousName       *string  `json:"previousName,omitempty"`
	Reason             string   `json:"reason,omitempty"`
	InstalledPaths     []string `json:"installedPaths"`
	UpstreamCommitTime string   `json:"upstreamCommitTime,omitempty"`
	Edited             bool     `json:"edited,omitempty"` // an update would replace the user's edits
}

type sourceDiffReply struct {
	Source            string        `json:"source"`
	UsedCredential    *bool         `json:"usedCredential,omitempty"`
	FetchFallback     string        `json:"fetchFallback,omitempty"`
	GitRef            *string       `json:"gitRef,omitempty"`
	NeedsCredential   bool          `json:"needsCredential"`
	UncheckableReason string        `json:"uncheckableReason,omitempty"`
	Skills            []sourceSkill `json:"skills"`
}

// reasonKeychain: nothing was compared because the keyring cannot be asked.
const reasonKeychain = "keychainUnavailable"

func diffSource(r *request) (any, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	raw, ok := r.param("source")
	if !ok {
		return nil, statusError(http.StatusUnprocessableEntity)
	}
	source := strings.TrimSpace(raw)
	var ref *string
	if v, ok := r.param("git_ref"); ok {
		ref = &v
	}
	auth := r.sourceAuth()
	anonymous, credentialed := false, false
	differ := &update.Differ{Deps: r.updateDeps(func(source string) string {
		token := auth.token(source)
		anonymous, credentialed = anonymous || token == "", credentialed || token != ""
		return token
	}, auth.blocked)}
	defer differ.Close()

	recorded, rows, err := differ.Merged(source, ref, s.scopesFor())
	out := sourceDiffReply{Source: source, GitRef: recorded, FetchFallback: differ.RestFallback(), Skills: []sourceSkill{}}
	if anonymous != credentialed {
		out.UsedCredential = &credentialed
	}
	var refusal *update.Refusal
	switch {
	case errors.Is(err, update.ErrCredentialsUnavailable):
		out.UncheckableReason = reasonKeychain
	case errors.As(err, &refusal):
		switch refusal.Kind {
		case update.NeedsCredential:
			out.NeedsCredential = true
		case update.Uncheckable:
			out.UncheckableReason = refusal.Reason
		case update.Ambiguous:
			return nil, fail(http.StatusBadRequest, "SOURCE_AMBIGUOUS", fmt.Sprintf(
				"Source '%s' matches %d repositories (%s); name one by its clone URL",
				git.RedactSourceCredentials(source), len(refusal.Origins), strings.Join(refusal.Origins, ", ")))
		default:
			if r.archive != "" {
				return nil, r.repoFailure(&update.FetchError{Detail: refusal.Detail})
			}
			// The detail can name an internal host or path.
			return nil, fail(http.StatusBadGateway, "SOURCE_FETCH_FAILED", "Failed to fetch source repository")
		}
	case err != nil:
		return nil, err
	}
	for _, row := range rows {
		v := sourceSkill{Name: row.Name, SkillPath: row.SkillPath, Description: row.Description, Version: row.Version,
			Author: row.Author, State: row.State, Reason: row.Reason, InstalledPaths: []string{},
			UpstreamCommitTime: row.UpstreamCommitTime, Edited: row.Edited}
		if row.State == update.StateRenamed { // a lock can hold an entry named ""
			v.PreviousName = &row.PreviousName
		}
		if row.InstalledIn != "" {
			v.InstalledPaths = []string{row.InstalledIn}
		}
		out.Skills = append(out.Skills, v)
	}
	return out, nil
}
