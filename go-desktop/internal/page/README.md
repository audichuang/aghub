# Pages

Each page is a package here with one entry, `View(e *page.Env, r *ui.Route)`,
already registered in `internal/app/routes.go`. A page ticket edits its own
package and adds its own files; nothing below needs a shared edit.

## The page

- `e` holds the translations (`T`), the API client, the query cache, the
  preferences store, the router, `Go(path)` and `Toast(options)`.
- Read data with `q := page.Use(e, query.X(e.API, ...))`, then `q.State()`,
  which follows changes. Call `Use` in `View` or in a `ui.DynamicOn`, never in
  a `ui.Dynamic`: each call fetches again.
- URL state is `r.Query("name")`; set it with `e.Router.Replace`.
- Shared pieces: this package (search and section headers, `Resources`,
  `SkillList`, `McpList`, `AgentSelector`, `ScopeControl`, `Selection`,
  `FloatingBar`, ...) and `internal/kit`.
- `Resources.Show` and other columns go in a row with `s.Align(s.Stretch)`.

## Stub data

`internal/stub/page_<page>.go`:

    func init() { serve("GET agents/{agent}/sub-agents", "subagents/list") }

with `internal/stub/fixtures/subagents/list.json`, and `list.empty.json` if the
empty state differs. Write fixtures from the DTOs in `crates/api`.

## Screenshot scenes

`cmd/uishots/scene_<page>.go` appends to `scenes` from `init`; name them
`<page>-<state>`. Render with `go run ./cmd/uishots -scene <page> -out <dir>`.

## Tests

`pagetest.Open(t, "/mcp?server=x", mcp.View, stub.Options{}, nil)` in an
external test package gives a `ui.Tester` on the page alone. After an action
that fetches, call `Settle`.
