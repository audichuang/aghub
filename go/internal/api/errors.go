package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/audit"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skills"
)

// errorBody is every error answer.
type errorBody struct {
	Error    string                 `json:"error"`
	Code     string                 `json:"code"`
	Rejected []model.RejectedTarget `json:"rejected_targets,omitempty"`
	refusal
}

// refusal is why content was not installed: the warning signs that stopped it.
// Judged is the content the refusal is about, which a request that says yes to it
// sends back.
type refusal struct {
	Skill    string            `json:"skill,omitempty"`
	Findings []audit.Finding   `json:"findings,omitempty"`
	Judged   map[string]string `json:"judged,omitempty"`
}

func refusalOf(err error) refusal {
	var refused *skills.FindingsError
	var resync *skills.ResyncError
	var rename *skills.RenameError
	switch {
	case errors.As(err, &refused):
		return refusal{refused.Name, refused.Findings, refused.Judged}
	case errors.As(err, &resync):
		return refusal{Judged: resync.Judged}
	case errors.As(err, &rename):
		return refusal{Judged: rename.Judged}
	}
	return refusal{}
}

// apiError is a failure with its HTTP status.
type apiError struct {
	status int
	body   errorBody
}

func (e *apiError) Error() string { return e.body.Error }

func fail(status int, code, message string) error {
	return &apiError{status, errorBody{Error: message, Code: code}}
}

// internal is a failure with no wire code of its own.
func internal(message string) error {
	return fail(http.StatusInternalServerError, "INTERNAL_ERROR", message)
}

// statusReply is what Rocket's catchers answer for a bare status.
func statusReply(status int) errorBody {
	switch status {
	case http.StatusUnprocessableEntity:
		return errorBody{Error: "Unprocessable entity — check your request body and parameters", Code: "UNPROCESSABLE_ENTITY"}
	case http.StatusInternalServerError:
		return errorBody{Error: "Internal server error", Code: "INTERNAL_SERVER_ERROR"}
	}
	reason := http.StatusText(status)
	if status == http.StatusRequestEntityTooLarge {
		reason = "Payload Too Large" // Go calls it "Request Entity Too Large"
	}
	return errorBody{Error: strconv.Itoa(status) + " " + reason, Code: "UNKNOWN_ERROR"}
}

func writeStatus(w http.ResponseWriter, status int) { writeJSON(w, status, statusReply(status)) }

// statusError is a bare status returned by a handler.
type statusError int

func (e statusError) Error() string { return http.StatusText(int(e)) }

// coded maps a wire code to its status and to the prefix the CLI's message
// carries and the API's does not.
var coded = map[string]struct {
	status            int
	cliPrefix, prefix string
}{
	model.CodeResourceNotFound:     {http.StatusNotFound, "Resource not found: ", ""},
	model.CodeResourceExists:       {http.StatusConflict, "Resource already exists: ", ""},
	model.CodeConfigNotFound:       {http.StatusNotFound, "Configuration file not found: ", "Config file not found: "},
	model.CodeUnsupportedOperation: {http.StatusUnprocessableEntity, "Unsupported operation for agent: ", ""},
	model.CodeValidationFailed:     {http.StatusUnprocessableEntity, "Agent validation failed: ", ""},
	model.CodeInvalidConfig:        {http.StatusBadRequest, "Invalid configuration: ", ""},
	model.CodeManagedResource:      {http.StatusBadRequest, "", ""},
	model.CodeJSONParse:            {http.StatusBadRequest, "JSON parsing error: ", ""},
	model.CodeSkillLock:            {http.StatusInternalServerError, "", ""},
	model.CodeMutationLockBusy:     {http.StatusConflict, "IO error: ", ""},
	model.CodeIO:                   {http.StatusInternalServerError, "IO error: ", ""},
}

// errorReply is the answer to a handler's failure.
func errorReply(err error) (int, errorBody) {
	var own *apiError
	var bare statusError
	var known *model.Error
	var refused *skills.FindingsError
	var resync *skills.ResyncError
	switch {
	case errors.As(err, &own):
		return own.status, own.body
	case errors.As(err, &resync):
		status, message := resyncFailure(resync)
		return status, errorBody{Error: message, Code: resync.Code, refusal: refusalOf(err)}
	case errors.As(err, &refused):
		return http.StatusConflict, errorBody{Error: refused.Error(), Code: refused.Code(), refusal: refusalOf(err)}
	case errors.As(err, &bare):
		return int(bare), statusReply(int(bare))
	case errors.As(err, &known):
		c, ok := coded[known.Code]
		if !ok {
			break
		}
		message := err.Error()
		if rest, ok := strings.CutPrefix(message, c.cliPrefix); ok && c.cliPrefix != "" {
			message = c.prefix + rest
			if known.Code == model.CodeResourceNotFound {
				message += " not found"
			} else if known.Code == model.CodeResourceExists {
				message += " already exists"
			}
		}
		return c.status, errorBody{Error: message, Code: known.Code, Rejected: known.Rejected}
	}
	return http.StatusInternalServerError, errorBody{Error: err.Error(), Code: "INTERNAL_ERROR"}
}

func writeError(w http.ResponseWriter, err error) {
	status, body := errorReply(err)
	writeJSON(w, status, body)
}
