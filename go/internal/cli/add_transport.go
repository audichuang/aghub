package cli

// The MCP transport add and update build from their flags.

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
)

// transportFlags is the flags as given; nil means absent.
type transportFlags struct {
	command, url, transport *string
	headers, env            []string
	timeout                 *uint64
}

func readTransportFlags(cmd *cobra.Command) transportFlags {
	f := cmd.Flags()
	t := transportFlags{command: flagText(cmd, "command"), url: flagText(cmd, "url"), transport: flagText(cmd, "transport")}
	t.headers, _ = f.GetStringArray("header")
	t.env, _ = f.GetStringArray("env")
	if f.Changed("timeout") {
		n, _ := f.GetUint64("timeout")
		t.timeout = &n
	}
	return t
}

// pairs splits each value at sep, nil when there are none.
func pairs(values []string, sep, flag, shape string, trim bool) (map[string]string, error) {
	var out map[string]string
	for _, value := range values {
		key, v, ok := strings.Cut(value, sep)
		if trim {
			key, v = strings.TrimSpace(key), strings.TrimSpace(v)
		}
		if !ok || key == "" {
			return nil, fmt.Errorf("%s must be %s, got '%s'", flag, shape, value)
		}
		if out == nil {
			out = map[string]string{}
		}
		out[key] = v
	}
	return out, nil
}

// parsed is the --header and --env maps, headers checked first.
func (t transportFlags) parsed() (headers, env map[string]string, err error) {
	if headers, err = pairs(t.headers, ":", "--header", "KEY:VALUE", true); err != nil {
		return nil, nil, err
	}
	env, err = pairs(t.env, "=", "--env", "KEY=VALUE", false)
	return headers, env, err
}

func checkTimeout(timeout *uint64) error {
	if timeout != nil && *timeout == 0 {
		return model.ValidationFailed("timeout must be greater than 0")
	}
	return nil
}

func remoteType(kind string) (model.TransportType, error) {
	switch kind {
	case "sse":
		return model.SSE, nil
	case "streamable-http":
		return model.StreamableHTTP, nil
	}
	return "", model.ValidationFailed("unknown transport type '" + kind + "' (expected sse or streamable-http)")
}

func splitCommand(command string) (string, []string, error) {
	words := strings.Fields(command)
	if len(words) == 0 {
		return "", nil, model.ValidationFailed("command cannot be empty")
	}
	return words[0], append([]string{}, words[1:]...), nil
}

// build is the transport of an add, nil when neither --command nor --url was
// given. kind is only consulted for a URL.
func (t transportFlags) build(command, url *string, kind string) (*model.McpTransport, error) {
	headers, env, err := t.parsed()
	if err != nil {
		return nil, err
	}
	if err := checkTimeout(t.timeout); err != nil {
		return nil, err
	}
	switch {
	case command != nil && url != nil:
		return nil, model.ValidationFailed("--command and --url are mutually exclusive")
	case command != nil:
		if headers != nil {
			return nil, model.ValidationFailed("--header is only valid with --url")
		}
		program, args, err := splitCommand(*command)
		if err != nil {
			return nil, err
		}
		return &model.McpTransport{Type: model.Stdio, Command: program, Args: args, Env: env, Timeout: t.timeout}, nil
	case url != nil:
		if env != nil {
			return nil, model.ValidationFailed("--env is only valid with --command")
		}
		if strings.TrimSpace(*url) == "" {
			return nil, model.ValidationFailed("url cannot be empty")
		}
		typ, err := remoteType(kind)
		if err != nil {
			return nil, err
		}
		return &model.McpTransport{Type: typ, URL: *url, Headers: headers, Timeout: t.timeout}, nil
	case headers != nil:
		return nil, model.ValidationFailed("--header is only valid with --url")
	case env != nil:
		return nil, model.ValidationFailed("--env is only valid with --command")
	}
	return nil, nil
}

// edit applies an update to the transport on disk: what is not given stays.
// --header and --env replace the whole map.
func (t transportFlags) edit(old model.McpTransport, headers, env map[string]string) (model.McpTransport, error) {
	var none model.McpTransport
	if err := checkTimeout(t.timeout); err != nil {
		return none, err
	}
	if t.command != nil && t.url != nil {
		return none, model.ValidationFailed("--command and --url are mutually exclusive")
	}
	out := old
	if t.timeout != nil {
		out.Timeout = t.timeout
	}
	switch {
	case t.command != nil:
		if headers != nil {
			return none, model.ValidationFailed("--header is only valid with --url")
		}
		if t.transport != nil {
			return none, model.ValidationFailed("--transport only applies to a URL server; pass --url to switch")
		}
		program, args, err := splitCommand(*t.command)
		if err != nil {
			return none, err
		}
		out = model.McpTransport{Type: model.Stdio, Command: program, Args: args, Env: env, Timeout: out.Timeout}
		if env == nil && old.Type == model.Stdio {
			out.Env = old.Env
		}
	case t.url != nil || old.Type != model.Stdio:
		if env != nil {
			return none, model.ValidationFailed("--env is only valid with --command")
		}
		typ := old.Type
		if typ == model.Stdio {
			typ = model.StreamableHTTP
		}
		if t.transport != nil {
			var err error
			if typ, err = remoteType(*t.transport); err != nil {
				return none, err
			}
		}
		out = model.McpTransport{Type: typ, URL: old.URL, Headers: headers, Timeout: out.Timeout}
		if t.url != nil {
			out.URL = *t.url
		}
		if headers == nil && old.Type != model.Stdio {
			out.Headers = old.Headers
		}
	default:
		if t.transport != nil {
			return none, model.ValidationFailed("--transport only applies to a URL server; pass --url to switch this stdio server")
		}
		if headers != nil {
			return none, model.ValidationFailed("--header is only valid with --url; pass --url to switch this stdio server")
		}
		if env != nil {
			out.Env = env
		}
	}
	if out.Type == model.Stdio && strings.TrimSpace(out.Command) == "" {
		return none, model.ValidationFailed("command cannot be empty")
	}
	if out.Type != model.Stdio && strings.TrimSpace(out.URL) == "" {
		return none, model.ValidationFailed("url cannot be empty")
	}
	return out, nil
}
