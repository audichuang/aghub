# Pages

One package per page, with one entry, `View(e *page.Env, r *ui.Route)`, already
in `internal/app/routes.go`. A ticket edits its package and adds the files below.

## The page

- `e` has `T`, `API`, `Queries`, `Store`, `Router`, `Go(path)`, `Toast(options)`.
- Read data with `q := page.Use(e, query.X(e.API, ...))`, then `q.State()`,
  which follows changes. Call `Use` in `View` or in a `ui.DynamicOn`, never in
  a `ui.Dynamic`: each call fetches again.
- URL state is `r.Query("name")`; set it with `e.Router.Replace`.
- Shared pieces: `internal/kit` and this package (headers, `Resources`,
  `SkillList`, `McpList`, `AgentSelector`, `ScopeControl`, `FloatingBar`, ...).
- `Resources.Show` and other columns go in a row with `s.Align(s.Stretch)`.

## Stub data

`internal/stub/page_<page>.go`:

    func init() { serve("GET agents/{agent}/sub-agents", "subagents/list") }

with `internal/stub/fixtures/subagents/list.json`, and `list.empty.json` if the
empty state differs. Write fixtures from the DTOs in `crates/api`.
Every route is recorded once (a second `serve` panics), and all pages get the
same answers: they describe one machine, so they must fit together. What the
request says can choose another fixture: `inProject("...")` when it names a
project, `about{"text sent", "fixture"}` when its body holds the text. A test
that needs another machine, or a write that half fails, puts `SubagentsNet` in
front. `Fail` and `Delay` reach the routes whose fixture is in the directory of
`Options.Page`, `Broken` any one route, `Undetected` leaves no agent detected.

## Screenshot scenes

`cmd/uishots/scene_<page>.go` appends to `scenes` from `init`; name them
`<page>-<state>`, which sets `Options.Page`. `loading: true` with a `Delay`
shoots before the data. `go run ./cmd/uishots -scene <page> -out <dir>`.

## Tests

`pagetest.Open(t, "/mcp?server=x", mcp.View, stub.Options{}, nil)` in an
external test package gives a `ui.Tester` on the page alone, `Options.Page`
being the package's directory. After an action that fetches, call `Settle`.
Another package's test wants every translation key found: where `e.T.T(x)` takes
a variable, end that line with `//keys: a b`, naming all it can be.
In `internal/stub` and `cmd/uishots`, one package each for all pages, start the
names you declare with the page's.
