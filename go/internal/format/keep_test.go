package format

import (
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

// A generated config is a list of lines, each with the server it belongs to,
// "" for the rest of the file. After an operation on one server every line that
// is not its own must still be there, byte for byte and in order.
type ownedLine struct{ owner, text string }

type generator struct {
	*rand.Rand
	lines []ownedLine
	n     int
}

func (g *generator) one(choices ...string) string { return choices[g.IntN(len(choices))] }
func (g *generator) chance(percent int) bool      { return g.IntN(100) < percent }
func (g *generator) id() string                   { g.n++; return fmt.Sprintf("c%d", g.n) }

func (g *generator) add(owner string, lines ...string) {
	for _, line := range lines {
		g.lines = append(g.lines, ownedLine{owner, line})
	}
}

// tail is a comment after code, or nothing.
func (g *generator) tail(mark string) string {
	if g.chance(30) {
		return g.one(" ", "   ") + mark + " " + g.id()
	}
	return ""
}

// floating is a comment nobody owns, between blank lines.
func (g *generator) floating(indent, mark string) {
	if g.chance(30) {
		g.add("", "", indent+mark+" floating "+g.id(), "")
	}
}

func (g *generator) above(owner, indent, mark string) {
	for range g.IntN(3) {
		g.add(owner, indent+mark+" above "+owner+" "+g.id())
	}
}

var generatedNames = []string{"alpha", "b-2", "with space", "dot.ted"}

func (g *generator) names() []string {
	names := slices.Clone(generatedNames)
	g.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	return names[:g.IntN(len(names)+1)]
}

func (g *generator) toml(id model.AgentType) {
	key := func(name string) string {
		if name == "alpha" && g.chance(30) {
			return "'alpha'"
		}
		return tomlKey(name)
	}
	other := func(i int) {
		g.above("", "", "#")
		g.add("", fmt.Sprintf("[ other . t%d ]%s", i, g.tail("#")))
		for _, line := range []string{
			"z = 0x1F", "y=1_000", "f = 3.140", "s = 'li[t'", "a.b = 1", "c = 2", "a . d = 3", "when = 1979-05-27 07:32:00Z", "n = nan",
			"  i = { k = 1,  j = 'x' }",
		} {
			if g.chance(40) {
				g.add("", line+g.tail("#"))
			}
		}
		if g.chance(30) {
			g.add("", "list = [ # "+g.id(), "  1, # "+g.id(), "", "  2 ]")
		}
		if g.chance(30) {
			g.add("", "text = \"\"\"", "# no comment", "[mcp_servers.fake]", "", "\"\"\"")
		}
	}
	g.above("", "", "#")
	g.add("", "")
	if g.chance(50) {
		g.add("", "model = 'm'"+g.tail("#"), "approval=\"never\"")
	}
	g.floating("", "#")
	names := g.names()
	split, parts := 0, []string(nil) // parts are sections next to servers written as lines
	layout := g.one("sections", "sections", "sections", "inline", "dotted", "table lines", "mixed", "mixed")
	others := g.IntN(3)
	sections := func(name string) {
		g.above(name, "", "#")
		header := "[mcp_servers." + key(name) + "]"
		if id == "mistral" {
			header = "[[mcp_servers]]"
		}
		g.add(name, header+g.tail("#"))
		indent := g.one("", "", "  ")
		remote := g.chance(30)
		if id == "mistral" {
			g.add(name, indent+"name = "+tomlString(name)+g.tail("#"))
		}
		if g.chance(30) {
			g.add(name, indent+"# note "+g.id())
		}
		switch {
		case remote:
			g.add(name, indent+"url = 'http://h'"+g.tail("#"))
			if id == "mistral" {
				g.add(name, indent+"transport = 'http'"+g.tail("#"))
			}
		default:
			g.add(name, indent+"command='run'"+g.tail("#"))
			if id == "mistral" {
				g.add(name, indent+"transport = 'stdio'"+g.tail("#"))
			}
			if g.chance(50) {
				g.add(name, indent+"args = [", indent+"  'a', # "+g.id(), indent+"  'b'", indent+"]")
			}
		}
		if g.chance(30) {
			g.add(name, indent+"cwd2 = '/x'"+g.tail("#"))
		}
		if g.chance(30) && id == "mistral" {
			g.add(name, indent+"disabled = true"+g.tail("#"))
		} else if g.chance(30) {
			g.add(name, indent+"enabled = "+g.one("true", "false")+g.tail("#"))
		}
		if !remote && g.chance(40) {
			if g.chance(50) {
				g.add(name, "", "# "+g.id())
			}
			parent := "[mcp_servers." + key(name) + "."
			if id == "mistral" {
				parent = "[mcp_servers."
			}
			g.add(name, parent+"env]"+g.tail("#"), indent+"K = 'v'"+g.tail("#"), indent+"J='w'")
		}
		if g.chance(20) {
			// It is not known to be about the server, so it stays without it.
			g.add("", "# end "+g.id(), "")
		} else if g.chance(20) {
			g.add("", "# [mcp_servers.parked]", "# command = 'p' "+g.id(), "")
		} else if g.chance(80) {
			g.add("", "")
		}
	}
	value := func(name string) string {
		out := "{ command = 'run',args=['a']"
		if id == "mistral" {
			out += ", transport = 'stdio', name = " + tomlString(name)
		}
		if g.chance(30) {
			out += ", env.K = 'v'"
		} else if g.chance(30) {
			out += ", env = {K='v'}"
		}
		return out + g.one(" }", "}")
	}
	switch {
	case id == "mistral" && layout != "sections":
		if g.chance(50) {
			var all []string
			for _, name := range names {
				all = append(all, value(name))
			}
			g.add("*", "mcp_servers = ["+strings.Join(all, ", ")+"]"+g.tail("#"))
			break
		}
		g.add("", "mcp_servers = ["+g.tail("#"))
		for i, name := range names {
			g.above(name, "  ", "#")
			comma := ","
			if i == len(names)-1 {
				comma = g.one(",", "")
			}
			g.add(name, "  "+value(name)+comma+g.tail("#"))
		}
		if len(names) > 0 {
			g.floating("  ", "#")
		}
		g.add("", "]"+g.tail("#"))
	case layout == "inline":
		var all []string
		for _, name := range names {
			all = append(all, key(name)+" = "+value(name))
		}
		g.add("*", "mcp_servers = { "+strings.Join(all, ", ")+" }"+g.tail("#"))
	case layout == "dotted" && len(names) > 0:
		g.add("", "")
		if g.chance(30) {
			split = g.IntN(len(names)) + 1
			names, parts = names[:split], names[split:]
		}
		for _, name := range names {
			g.above(name, "", "#")
			g.add(name, "mcp_servers."+key(name)+".command = 'run'"+g.tail("#"), "mcp_servers . "+key(name)+".cwd2 = '/x'")
			if g.chance(40) {
				g.add(name, "mcp_servers."+key(name)+".env.K = 'v'")
			}
			g.floating("", "#")
		}
	}
	for i := range others {
		if g.chance(50) {
			other(i)
			g.add("", "")
		}
	}
	switch layout {
	case "sections":
		if id != "mistral" && g.chance(30) {
			g.add("", "[mcp_servers]"+g.tail("#"), "")
		}
		for _, name := range names {
			sections(name)
			g.floating("", "#")
		}
	case "table lines", "mixed":
		if id == "mistral" {
			break
		}
		if layout == "mixed" {
			split = g.IntN(len(names) + 1)
			names, parts = names[:split], names[split:]
			if len(parts) > 0 && g.chance(50) {
				sections(parts[0])
				parts = parts[1:]
			}
		}
		g.above("", "", "#")
		g.add("", "[mcp_servers]"+g.tail("#"))
		for _, name := range names {
			g.above(name, "", "#")
			if g.chance(50) {
				g.add(name, key(name)+" = "+value(name)+g.tail("#"))
			} else {
				g.add(name, key(name)+".command = 'run'", key(name)+" . args = ['a']"+g.tail("#"))
			}
			g.floating("", "#")
		}
		g.add("", "")
	}
	for _, name := range parts {
		sections(name)
		g.floating("", "#")
	}
	for i := range others {
		other(10 + i)
		g.floating("", "#")
	}
}

func (g *generator) yaml() {
	other := func(i int) {
		g.above("", "", "#")
		key := fmt.Sprintf("o%d", i)
		switch g.IntN(5) {
		case 0:
			g.add("", key+": 0x1F"+g.tail("#"))
		case 1:
			g.add("", key+":"+g.tail("#"), "    b: 'q'", "    a: \"d\\x41\""+g.tail("#"), "    # deep "+g.id())
		case 2:
			g.add("", key+": |", "  # text", "", "  mcp_servers:", "")
		case 3:
			g.add("", key+": {b: 1,  a: [x, 'y']}"+g.tail("#"), key+"l:", "- 1", "- 2 # "+g.id())
		case 4:
			g.add("", key+": >-", "  folded", "  text")
		}
	}
	g.above("", "", "#")
	if g.chance(20) {
		g.add("", "---")
	}
	g.add("", "model: m"+g.tail("#"))
	for i := range g.IntN(3) {
		other(i)
	}
	names := g.names()
	switch style := g.one("block", "block", "block", "absent", "empty", "flow"); {
	case style == "absent":
	case style == "empty" || len(names) == 0:
		g.above("", "", "#")
		g.add("*", "mcp_servers:"+g.one("", " {}", " null", " ~")+g.tail("#"))
	case style == "flow":
		var all []string
		for _, name := range names {
			all = append(all, strings.TrimSpace(yamlText(serdeyaml.String(name)))+": {command: run, args: [a]}")
		}
		g.add("*", "mcp_servers: {"+strings.Join(all, ", ")+"}"+g.tail("#"))
	default:
		g.above("", "", "#")
		g.add("*", "mcp_servers:"+g.tail("#"))
		in := g.one("  ", "    ", " ")
		g.floating(in, "#")
		for _, name := range names {
			g.above(name, in, "#")
			key := g.one(name, "'"+name+"'", "\""+name+"\"")
			if g.chance(15) {
				g.add(name, in+key+": {command: 'run', args: [a, \"b\"], x: 1}"+g.tail("#"))
				continue
			}
			g.add(name, in+key+":"+g.tail("#"))
			child := in + g.one("  ", "    ")
			if g.chance(30) {
				g.add(name, child+"# note "+g.id())
			}
			if g.chance(70) {
				g.add(name, child+"command: "+g.one("run", "'run'", "\"run\"")+g.tail("#"))
				switch g.IntN(4) {
				case 0:
					g.add(name, child+"args: [a, 'b']"+g.tail("#"))
				case 1:
					g.add(name, child+"args:"+g.tail("#"), child+"- a # "+g.id(), child+"- 'b'"+g.tail("#"))
				case 2:
					g.add(name, child+"args: # "+g.id(), child+"  - a", "", child+"  - |-", child+"    # text")
				}
				if g.chance(40) {
					g.add(name, child+"env:"+g.tail("#"), child+"  # e "+g.id(), child+"  K: 'v'"+g.tail("#"))
				}
			} else {
				g.add(name, child+"url: http://h"+g.tail("#"))
			}
			if g.chance(40) {
				g.add(name, child+"sampling: {b: 1, a: yes}"+g.tail("#"))
			}
			if g.chance(40) {
				g.add(name, child+"enabled: "+g.one("true", "false")+g.tail("#"))
			}
			if g.chance(20) {
				g.add(name, child+"# end "+g.id())
			} else if g.chance(20) {
				g.add("", in+"# parked:", in+"#   command: p "+g.id(), "")
			}
			if g.chance(30) {
				g.add("", "")
			}
			g.floating(in, "#")
		}
	}
	for i := range g.IntN(3) {
		other(10 + i)
	}
	if g.chance(30) {
		g.add("", "", "# end "+g.id())
	}
}

func (g *generator) json(d *agents.Dialect) {
	path := strings.Split(d.ServerKey, ".")
	switch d.Format {
	case agents.OpenCodeJSON:
		path = []string{"mcp"}
	case agents.OpenClawJSON:
		path = []string{"mcp", "servers"}
	}
	mark := "//"
	g.above("", "", mark)
	g.add("", "{"+g.tail(mark))
	in := g.one("  ", "\t", "    ")
	g.above("", in, mark)
	g.add("", in+"\"theme\" : \"d\\u0041\","+g.tail(mark), "", in+"\"n\": [1.0,1e2, /* x */ 3],")
	indent := in
	for _, key := range path {
		owner := ""
		if indent += in; len(indent) == len(in)*(len(path)+1) {
			owner = "{}" // folded when it becomes empty
		}
		g.add(owner, indent[len(in):]+quoteJSON(key)+": {"+g.tail(mark))
	}
	names := g.names()
	commas := g.chance(30) // trailing ones
	for i, name := range names {
		comma := ","
		if i == len(names)-1 && !commas {
			comma = ""
		}
		g.above(name, indent, mark)
		g.add(name, indent+quoteJSON(name)+": {"+g.tail(mark))
		child := indent + in
		if g.chance(30) {
			g.add(name, child+"// note "+g.id())
		}
		command := "\"command\": \"run\", \"args\": [\"a\", \"b\"]"
		if d.Format == agents.OpenCodeJSON {
			command = "\"type\": \"local\", \"command\": [\"run\", \"a\"]"
		}
		g.add(name, child+command+","+g.tail(mark))
		if g.chance(40) {
			g.add(name, child+"\"env\": { \"K\": \"v\" },"+g.tail(mark))
		}
		g.add(name, child+"\"extra\": 1.50"+g.tail(mark), indent+"}"+comma+g.tail(mark))
		if g.chance(20) {
			g.add("", "")
		} else if g.chance(20) {
			g.add("", indent+"// \"parked\": { \"command\": \"p\" }, "+g.id(), "")
		}
		if i < len(names)-1 || commas {
			g.floating(indent, mark)
		}
	}
	for i := range path {
		indent = strings.Repeat(in, len(path)-i)
		comma := ""
		if i == len(path)-1 {
			comma = ","
		}
		g.add([]string{"{}", ""}[btoi(i > 0)], indent+"}"+comma+g.tail(mark))
	}
	g.add("", in+"\"last\": null"+g.tail(mark), "}")
}

func quoteJSON(s string) string { return "\"" + s + "\"" }

func (g *generator) change(d *agents.Descriptor, servers []model.McpServer) (what, target string, out []model.McpServer) {
	out = slices.Clone(servers)
	fresh := model.McpServer{Name: g.one("new", "a.new", "Zz"), Enabled: true, Transport: stdio("cmd", []string{"x", "y # z"}, map[string]string{"E": "1", "a b": "'\""})}
	if g.chance(30) && d.MCPRemote {
		fresh.Transport = remote(model.StreamableHTTP, "https://n", map[string]string{"H": "v"})
	}
	if len(out) == 0 || g.chance(20) {
		return "add", fresh.Name, append(out, fresh)
	}
	i := g.IntN(len(out))
	target = out[i].Name
	s := &out[i]
	switch op := g.IntN(7); {
	case op == 0 && d.MCPEnableDisable:
		s.Enabled = !s.Enabled
		return "toggle", target, out
	case op == 1:
		s.Transport.Env = map[string]string{"K": "changed", "New": "n"}
		s.Transport.Headers = nil
		if s.Transport.Type == model.Stdio {
			return "env", target, out
		}
		s.Transport.Env = nil
		s.Transport.Headers = map[string]string{"H": "v"}
		return "headers", target, out
	case op == 2:
		s.Transport = stdio("other", []string{"p"}, s.Transport.Env)
		return "command", target, out
	case op == 3 && d.MCPRemote:
		s.Transport = remote(model.StreamableHTTP, "https://n", nil)
		return "url", target, out
	case op == 4:
		s.Name = fresh.Name
		return "rename", target, out
	}
	return "delete", target, slices.Delete(out, i, i+1)
}

func generate(id model.AgentType, seed uint64) (g *generator, source string) {
	g = &generator{Rand: rand.New(rand.NewPCG(seed, 7))}
	d := agents.Get(id)
	newline := g.one("\n", "\n", "\r\n")
	switch d.MCP.Format {
	case agents.HermesYAML:
		g.yaml()
	case agents.CodexTOML, agents.GrokTOML, agents.MistralTOML:
		g.toml(id)
	default:
		g.json(d.MCP)
	}
	var b strings.Builder
	if d.MCP.Format != agents.HermesYAML && strings.Contains(string(d.MCP.Format), "toml") && g.chance(10) {
		b.WriteString("\ufeff")
	}
	for i, line := range g.lines {
		b.WriteString(line.text)
		if i < len(g.lines)-1 || g.chance(80) {
			b.WriteString(newline)
		}
	}
	return g, b.String()
}

// solid is the lines that are not blank, with their line breaks; what follows
// the last line is not compared.
func solid(text string) []string {
	var out []string
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

func checkKeeps(t *testing.T, id model.AgentType, seed uint64) {
	t.Helper()
	d := agents.Get(id)
	g, source := generate(id, seed)
	servers, err := Parse(d.MCP, source)
	if err != nil {
		t.Fatalf("%s %d: the generated file does not parse: %v\n%s", id, seed, err, source)
	}
	what, target, next := g.change(d, servers)
	fail := func(format string, args ...any) {
		t.Helper()
		out, _ := Serialize(d.MCP, next, source)
		t.Errorf("%s %d %s %q: %s\n--- before\n%s\n--- after\n%s", id, seed, what, target, fmt.Sprintf(format, args...), source, out)
	}
	want, err := rewrite(d.MCP, next, source)
	if err != nil {
		t.Fatalf("%s %d: %v", id, seed, err)
	}
	out, err := Serialize(d.MCP, next, source)
	if err != nil {
		t.Fatalf("%s %d: %v", id, seed, err)
	}
	if !Same(d.MCP, out, want) {
		fail("not what Rust writes:\n%s", want)
		return
	}
	reread, err := Parse(d.MCP, out)
	if err != nil {
		fail("%v", err)
		return
	}
	for _, s := range next {
		i := slices.IndexFunc(reread, func(r model.McpServer) bool { return r.Name == s.Name })
		if i < 0 || !touched(servers, s) && !Equal(reread[i], s) {
			fail("server %q is wrong", s.Name)
		}
	}
	plain := func(line string) string {
		// A comma may come or go before a neighbour.
		if strings.Contains(string(d.MCP.Format), "json") {
			line = strings.ReplaceAll(line, ",", "")
		} else if id == "mistral" && strings.HasPrefix(line, "  {") {
			line = strings.ReplaceAll(line, "},", "}")
		}
		return strings.TrimRight(line, "\r\n") + strings.Repeat("\r", btoi(strings.HasSuffix(line, "\r\n")))
	}
	after := solid(out)
	at, lines := 0, 0
	physical := strings.SplitAfter(strings.TrimPrefix(source, "\ufeff"), "\n")
	for i, line := range g.lines {
		if line.owner == target || line.owner == "*" || line.owner == "{}" && len(next) == 0 || strings.TrimSpace(line.text) == "" {
			continue
		}
		lines++
		found := false
		for ; at < len(after) && !found; at++ {
			found = plain(after[at]) == plain(physical[i]) ||
				i == len(g.lines)-1 && strings.TrimRight(after[at], "\r\n") == strings.TrimRight(physical[i], "\r\n")
		}
		if !found {
			fail("line lost: %q", physical[i])
			return
		}
	}
	if what == "delete" && !slices.ContainsFunc(g.lines, func(l ownedLine) bool { return l.owner == "*" || l.owner == "{}" && len(next) == 0 }) && len(after) != lines {
		fail("%d lines left, want %d", len(after), lines)
	}
	if what == "toggle" || what == "rename" {
		for _, line := range g.lines {
			// Rust drops what aghub does not know from a renamed server.
			if what == "rename" && line.owner != "" && regexp.MustCompile("cwd2|extra|sampling|x: 1").MatchString(line.text) {
				continue
			}
			mark := strings.LastIndex(line.text, " c")
			if mark >= 0 && strings.ContainsAny(line.text, "#/") && !strings.Contains(line.text, "abled") &&
				!(id == "opencode" && strings.Contains(line.text, "\"env\"")) && // Rust spells it "environment"
				!strings.Contains(out, line.text[mark:]) {
				fail("comment lost: %q", line.text)
			}
		}
	}
	// Doing nothing changes nothing.
	if same, err := Serialize(d.MCP, servers, source); err != nil || same != source && strings.TrimSpace(source) != "" {
		fail("a save without a change wrote\n%s", same)
	}
}

func TestSerializeKeepsTheRestOfTheFile(t *testing.T) {
	ids := []model.AgentType{"codex", "grok", "mistral", "hermes", "claude", "cline", "zed", "opencode", "openclaw"}
	seeds := uint64(1500)
	if n, err := strconv.Atoi(os.Getenv("AGHUB_KEEP_SEEDS")); err == nil {
		seeds = uint64(n)
	}
	for _, id := range ids {
		t.Run(string(id), func(t *testing.T) {
			t.Parallel()
			failed := 0
			for seed := range seeds {
				if checkKeeps(t, id, seed); t.Failed() {
					if failed++; failed == 3 {
						return
					}
				}
			}
		})
	}
}
