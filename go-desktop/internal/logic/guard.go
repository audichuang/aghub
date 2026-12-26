package logic

// What the Go server leaves to the user to decide (go/README.md, "Edited skills
// and warning signs"). The React app and the Rust server have none of it.

import (
	"maps"
	"slices"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

const (
	CodeLocallyEdited = "SKILL_LOCALLY_EDITED"
	CodeAuditBlocked  = "SKILL_AUDIT_BLOCKED"
	CodeAuditFailed   = "SKILL_AUDIT_FAILED"
	// The content is not what the user said yes to.
	CodeContentChanged = "SKILL_CONTENT_CHANGED"
)

// IsAuditCode reports content kept out by the warning-sign check.
func IsAuditCode(code string) bool { return code == CodeAuditBlocked || code == CodeAuditFailed }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// RefusalKey is the result line of a refused skill, "" when code is no refusal.
// It stands in for the server's words, which name CLI flags.
func RefusalKey(code string) string {
	var key string
	switch code {
	case CodeLocallyEdited:
		key = "guardKeptLine"
	case CodeAuditBlocked:
		key = "guardBlockedLine"
	case CodeAuditFailed:
		key = "guardUncheckedLine"
	case CodeContentChanged:
		key = "guardChangedLine"
	}
	return key
}

// AuditRules are the rules of go/internal/audit, each with a sentence in the
// locales; a test holds the two together.
var AuditRules = []string{
	"agent-instructions-file", "archive", "bidi-control", "compiled-code", "credential-access",
	"credential-access-network", "decode-exec", "disable-protection", "download-exec", "encoded-blob",
	"hidden-text", "instruction-hide", "instruction-run-script", "instruction-run-unasked",
	"instruction-skip-approval", "invisible-character", "native-executable", "not-checked", "outside-link",
	"preapproved-tools", "runs-on-load", "skill-hooks", "vendored-code",
}

// AuditRuleKey is the sentence of a rule, a general one for a rule of a newer
// server.
func AuditRuleKey(rule string) string {
	if !slices.Contains(AuditRules, rule) {
		return "auditRuleOther"
	}
	return "auditRule." + rule
}

// Consent is what the user said yes to. It only grows, so the same question is
// never asked twice. Judged is the content it is about, as the refusal gave it.
type Consent struct {
	Overwrite, Accept bool
	Judged            map[string]string
}

// Stopped is a skill the warning-sign check kept out.
type Stopped struct {
	Skill, Code string
	Findings    []api.Finding
}

// SplitRefusals takes out of an outcome's failures the skills the user has to
// decide about: they are no errors.
func SplitRefusals(o *ApplyAllOutcome) (edited []string, stopped []Stopped) {
	o.Failures = slices.DeleteFunc(o.Failures, func(r api.ApplySkillUpdateResponse) bool {
		switch code := deref(r.Code); {
		case code == CodeLocallyEdited:
			edited = append(edited, r.Name)
		case IsAuditCode(code):
			stopped = append(stopped, Stopped{r.Name, code, r.Findings})
		default:
			return false
		}
		return true
	})
	return edited, stopped
}

// OnlyNames keeps of batches what names holds.
func OnlyNames(batches []SourceUpdateBatch, names []string) []SourceUpdateBatch {
	var out []SourceUpdateBatch
	for _, b := range batches {
		b.Names = filter(b.Names, func(n string) bool { return slices.Contains(names, n) })
		if len(b.Names) > 0 {
			out = append(out, b)
		}
	}
	return out
}

// MergeInstall replaces the rows of the labels sent again with their new ones.
func MergeInstall(rows, again []api.GitInstallResultEntry, labels []string) []api.GitInstallResultEntry {
	kept := filter(rows, func(r api.GitInstallResultEntry) bool { return !slices.Contains(labels, r.Name) })
	return append(kept, again...)
}

// JudgedInstalls is the content that the refused rows are about.
func JudgedInstalls(rows []api.GitInstallResultEntry) map[string]string {
	var out map[string]string
	for _, r := range rows {
		out = MergeJudged(out, r.Judged)
	}
	return out
}

// MergeJudged adds more to judged, which stays nil for a server without it.
func MergeJudged(judged, more map[string]string) map[string]string {
	if judged == nil && more != nil {
		judged = map[string]string{}
	}
	maps.Copy(judged, more)
	return judged
}

// StoppedInstalls is the skills of an install that the warning-sign check kept
// out, once each, and the labels the server's rows name them by.
func StoppedInstalls(rows []api.GitInstallResultEntry) (stopped []Stopped, labels []string) {
	for _, r := range rows {
		if !IsAuditCode(r.Code) || slices.Contains(labels, r.Name) {
			continue
		}
		labels = append(labels, r.Name)
		skill := r.Skill
		if skill == "" {
			skill = r.Name
		}
		stopped = append(stopped, Stopped{skill, r.Code, r.Findings})
	}
	return stopped, labels
}
