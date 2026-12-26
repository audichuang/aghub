package platform

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/server"
)

// serverLog puts what the API says into the app's log, line by line.
type serverLog struct{}

func (serverLog) Write(p []byte) (int, error) {
	slog.Info(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// StartServer runs aghub's API inside the app on a free loopback port, as the
// Tauri build embeds aghub-api. base is what api.New takes. The data root is
// the one every aghub program shares, not the bundle identifier's directory.
func StartServer(o server.Options) (s *server.Server, base string, err error) {
	o.Log = serverLog{}
	// As the Tauri build's start_server: said in the log, on every start.
	if hint := server.LegacyInferenceHint(o.AppDataDir); hint != "" {
		slog.Warn(hint)
	}
	if s, err = server.Start(context.Background(), o); err != nil {
		slog.Error("embedded API server did not start", "error", err)
		return nil, "", err
	}
	slog.Info("embedded API server", "port", s.Port())
	return s, "http://127.0.0.1:" + strconv.Itoa(s.Port()) + "/api/v1", nil
}
