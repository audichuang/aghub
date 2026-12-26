package stub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
)

// PluginDetails answers the detail of the plugin asked for from inner's list,
// where the one recorded detail is frontend-design's whichever is asked.
func PluginDetails(inner http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("plugin_id")
		if r.URL.Path == "/api/v1/plugins/detail" && id != "frontend-design@claude-plugins-official" {
			list := httptest.NewRecorder()
			inner.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/v1/plugins", nil))
			var answer struct{ Plugins []map[string]any }
			json.Unmarshal(list.Body.Bytes(), &answer)
			for _, p := range answer.Plugins {
				if p["id"] == id {
					p["provided_skills"] = []any{}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(p)
					return
				}
			}
		}
		inner.ServeHTTP(w, r)
	})
}
