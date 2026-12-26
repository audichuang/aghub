package subagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
)

// The tests of crates/agents/src/sub_agents.rs, agents/codex/sub_agent.rs and
// crates/markdown, with the same literals. The ones about saving (file names,
// symlinked targets, file modes) belong to the write commands.

var (
	flat        = agents.SubAgentFormat{Suffix: ".md"}
	copilot     = agents.SubAgentFormat{Suffix: ".agent.md"}
	antigravity = agents.SubAgentFormat{NestedFile: "agent.md"}
)

func put(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, dir string, f agents.SubAgentFormat) []model.SubAgent {
	t.Helper()
	out, err := loadMarkdown(dir, f)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func expect(t *testing.T, a model.SubAgent, name, description, instruction string) {
	t.Helper()
	text := func(s *string) string {
		if s == nil {
			return "<none>"
		}
		return *s
	}
	if a.Name != name || text(a.Description) != description || text(a.Instruction) != instruction {
		t.Errorf("got %q %q %q, want %q %q %q", a.Name, text(a.Description), text(a.Instruction),
			name, description, instruction)
	}
}

func only(t *testing.T, list []model.SubAgent) model.SubAgent {
	t.Helper()
	if len(list) != 1 {
		t.Fatalf("%d agents: %+v", len(list), list)
	}
	return list[0]
}

func named(name, description, instruction string) model.SubAgent {
	return model.SubAgent{Name: name, Description: &description, Instruction: &instruction}
}

func render(t *testing.T, a model.SubAgent) string {
	t.Helper()
	text, err := Render(a)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestParseFile(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "my-agent.md", "---\nname: My Agent\ndescription: does stuff\n---\nDo the thing.")
	expect(t, only(t, load(t, dir, flat)), "My Agent", "does stuff", "Do the thing.")

	dir = t.TempDir()
	put(t, dir, "plain.md", "Just plain text.")
	expect(t, only(t, load(t, dir, flat)), "plain", "<none>", "Just plain text.")
}

func TestRenderedFileLoadsBack(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "test-agent.md", render(t, named("Test Agent", "desc: with colon", "Do X.")))
	expect(t, only(t, load(t, dir, flat)), "Test Agent", "desc: with colon", "Do X.")

	// The directory is the identity of the nested layout, and SourcePath the
	// file inside it.
	dir = t.TempDir()
	put(t, dir, "code-reviewer/agent.md", render(t, named("Code Reviewer", "d", "Do X.")))
	a := only(t, load(t, dir, antigravity))
	expect(t, a, "code-reviewer", "d", "Do X.")
	if *a.SourcePath != filepath.Join(dir, "code-reviewer", "agent.md") {
		t.Error(*a.SourcePath)
	}
}

func TestLayouts(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "reviewer.agent.md", "Just a body.\n")
	put(t, dir, "README.md", "not an agent")
	expect(t, only(t, load(t, dir, copilot)), "reviewer", "<none>", "Just a body.\n")

	dir = t.TempDir()
	put(t, dir, "reviewer.agent.md", "---\ndescription: Reviews code\n---\n\nBody here.\n")
	expect(t, only(t, load(t, dir, copilot)), "reviewer", "Reviews code", "\nBody here.\n")

	dir = t.TempDir()
	put(t, dir, "stray.md", "not an agent")
	if err := os.Mkdir(filepath.Join(dir, "empty-shell"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := load(t, dir, antigravity); len(got) != 0 {
		t.Error(got)
	}
}

func TestFileNameOutranksFrontmatterNameExceptForPlainMarkdown(t *testing.T) {
	const content = "---\nname: Code Reviewer\ndescription: d\n---\n\nBody.\n"
	dir := t.TempDir()
	put(t, dir, "reviewer.agent.md", content)
	expect(t, only(t, load(t, dir, copilot)), "reviewer", "d", "\nBody.\n")
	put(t, dir, "reviewer.md", content)
	if err := os.Remove(filepath.Join(dir, "reviewer.agent.md")); err != nil {
		t.Fatal(err)
	}
	expect(t, only(t, load(t, dir, flat)), "Code Reviewer", "d", "\nBody.\n")
}

func TestUnmodelledFrontmatterKeysSurvive(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "reviewer.agent.md",
		"---\nname: reviewer\ndescription: old\ntools: [\"read\", \"edit\"]\nmodel: gpt-5.2\n---\n\nBody.\n")
	a := only(t, load(t, dir, copilot))
	// A rename writes to a path with nothing to read back: the keys can only
	// come off the model.
	description := "new"
	a.Name, a.Description = "code-reviewer", &description
	text := render(t, a)
	for _, want := range []string{"description: new", "model: gpt-5.2", "read", "edit"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is gone:\n%s", want, text)
		}
	}
}

func TestSymlinks(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "secret.md", "TOP_SECRET")
	put(t, dir, "outside.toml", "name = \"outside\"\ndeveloper_instructions = \"secret\"\n")
	link := func(target, name string) {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, name); err != nil {
			t.Skip("symlinks unavailable: ", err) // Windows without the privilege
		}
	}
	link(filepath.Join(dir, "secret.md"), filepath.Join(dir, "agents", "leak.md"))
	link(filepath.Join(dir, "outside.toml"), filepath.Join(dir, "agents", "evil.toml"))
	if got := load(t, filepath.Join(dir, "agents"), flat); len(got) != 0 {
		t.Error(got)
	}
	if got := loadCodex(filepath.Join(dir, "agents")); len(got) != 0 {
		t.Error(got)
	}

	// Project containment: a config dir linked out of the project is refused,
	// a project root reached through a link is not.
	project := filepath.Join(dir, "project")
	// Windows picks a file or directory link by what the target is now.
	if err := os.Mkdir(filepath.Join(dir, "outside-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	link(filepath.Join(dir, "outside-dir"), filepath.Join(project, ".claude"))
	if ensureWithin(filepath.Join(project, ".claude", "agents"), project) == nil {
		t.Error("an escaping .claude was accepted")
	}
	real := filepath.Join(dir, "real")
	if err := os.MkdirAll(filepath.Join(real, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(dir, "linked")
	link(real, linked)
	for _, root := range []string{real, linked} {
		if ensureWithin(filepath.Join(root, ".claude", "agents"), root) != nil {
			t.Error(root)
		}
	}
}

func TestCodexFiles(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "reviewer.toml", "name = \"reviewer\"\ndescription = \"PR reviewer\"\n"+
		"developer_instructions = \"Review code like an owner.\"\nmodel = \"gpt-5.4\"\n")
	expect(t, only(t, loadCodex(dir)), "reviewer", "PR reviewer", "Review code like an owner.")

	dir = t.TempDir()
	put(t, dir, "my-agent.toml", "developer_instructions = \"Do something.\"\n")
	expect(t, only(t, loadCodex(dir)), "my-agent", "<none>", "Do something.")

	out := RenderCodex(named("reviewer", "Updated desc", "New instructions."),
		"name = \"reviewer\"\ndescription = \"PR reviewer\"\ndeveloper_instructions = \"Review code.\"\n"+
			"model = \"gpt-5.4\"\nsandbox_mode = \"read-only\"\n")
	for _, want := range []string{"Updated desc", "New instructions.", "gpt-5.4", "read-only"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is gone:\n%s", want, out)
		}
	}

	dir = t.TempDir()
	put(t, dir, "test-agent.toml", RenderCodex(named("Test Agent", "A test agent", "Do X."), ""))
	expect(t, only(t, loadCodex(dir)), "Test Agent", "A test agent", "Do X.")
}

func TestMarkdownFrontmatter(t *testing.T) {
	for _, c := range []struct{ content, name, description, body string }{
		{"---\nname: foo\n---\nHello", "foo", "<none>", "Hello"},
		{"---\nname: foo\ndescription: bar\n---\nBody", "foo", "bar", "Body"},
		{"No frontmatter here", "stem", "<none>", "No frontmatter here"},
		{"---\nname: x\n---\nbody", "x", "<none>", "body"},
		{"---\nname: foo\n---\n", "foo", "<none>", ""},
		{"---\nname: foo\n---", "foo", "<none>", ""},
		{render(t, named("hello", "world: colon", "body text")), "hello", "world: colon", "body text"},
	} {
		expect(t, Parse(c.content, "stem"), c.name, c.description, c.body)
	}
}
