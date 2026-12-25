package audit

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/audichuang/aghub/go/internal/serdeyaml"
	"github.com/audichuang/aghub/go/internal/skill"
)

// pattern is a regexp behind the literals one of which it needs: looking for
// those first is what keeps a large folder fast. Every pattern is written in
// lower case and matched against the lowered line.
type pattern struct {
	need []string
	re   *regexp.Regexp
}

func compile(need, expr string) pattern {
	return pattern{strings.Split(need, ","), regexp.MustCompile(expr)}
}

// find is the leftmost match as FindStringSubmatchIndex, nil for none.
func (p pattern) find(s string) []int {
	if p.re == nil || !slices.ContainsFunc(p.need, func(n string) bool { return strings.Contains(s, n) }) {
		return nil
	}
	return p.re.FindStringSubmatchIndex(s)
}

type rules struct {
	lines map[string]pattern

	decode, execute        map[kind]pattern
	credential, network    pattern
	profile                pattern // matched with its case
	invocation             pattern
	urgent, unasked        pattern
	host, inline, assigned *regexp.Regexp
}

var compiled = sync.OnceValue(func() *rules {
	re := regexp.MustCompile
	// A URL or a variable after the downloader, so that prose naming "curl | sh"
	// is not a command.
	const fetch = `(curl|wget)\b[^|]*(https?:|\$|[\w-]+\.[a-z]{2,}/)`
	const interpreter = `(sudo\s+(-\S+\s+)*)?((ba|z|da|k)?sh|python[0-9.]*|node|perl|ruby)`
	return &rules{
		lines: map[string]pattern{
			// The download is the program: piped or substituted into an
			// interpreter that is given nothing else to run.
			"download-exec": compile("curl,wget,iwr,irm,invoke-,download,certutil,mshta,bitsadmin,regsvr32,rundll32,exec,eval",
				`\b`+fetch+`[^|]*\|\s*(sudo\s+(-\S+\s+)*)?(ba|z|da|k)?sh\b(\s+-[a-bd-z]+\b|\s+--)*\s*($|[;&|)\\"'\x60#>])`+
					`|\b`+fetch+`[^|]*\|\s*(sudo\s+(-\S+\s+)*)?(python[0-9.]*|node|perl|ruby)\b(\s+-)?\s*($|[;&|)\\"'\x60#>])`+
					`|(\b(ba|z)?sh|\bsource|\beval|(^|\s)\.)\s+(-c\s+)?["']?(<|\$)\(\s*(curl|wget)\b[^)]*(https?:|\$|[\w-]+\.[a-z]{2,}/)`+
					`|\b(iwr|irm|invoke-webrequest|invoke-restmethod|downloadstring)\b.*\|\s*(iex|invoke-expression)\b`+
					`|\b(iex|invoke-expression)\b.*(\biwr\b|\birm\b|invoke-webrequest|invoke-restmethod|downloadstring|downloaddata)`+
					`|\bcertutil(\.exe)?\b.*\s[-/](urlcache|decode|decodehex)\b`+
					`|\bmshta(\.exe)?\b.*(https?:|javascript:|vbscript:)`+
					`|\bbitsadmin(\.exe)?\b.*/transfer\b`+
					`|\bregsvr32(\.exe)?\b.*/i:\s*["']?https?:`+
					`|\brundll32(\.exe)?\b.*javascript:`+
					`|\b(exec|eval)\s*\(.*(urlopen\(|requests\.get\(|\bfetch\()`),
			// The same, spelled with a decoder.
			"decode-exec": compile("base64,openssl,xxd,powershell,pwsh",
				`(base64\s+(-d\b|-di\b|--decode)|openssl\s+(enc|base64)\b.*\s-d\b|\bxxd\s+-r)[^|]*\|\s*`+interpreter+`\b`+
					`|(\beval\b|\b(ba|z)?sh\s+-c)\s+["']?\$\([^)]*base64\s+(-d\b|--decode)`+
					`|\b(powershell|pwsh)(\.exe)?\b.*\s-(e|ec|enc|encodedcommand)\s+["']?[a-z0-9+/]{16,}`),
			"disable-protection": compile("mppreference,spctl,csrutil,netsh,setenforce,disable,turn off,deactivate",
				`\bset-mppreference\b.*-disable|\badd-mppreference\b.*-exclusion|\bspctl\s+--(master|global)-disable`+
					`|\bcsrutil\s+disable\b|\bnetsh\s+advfirewall\b.*\bstate\s+off\b|\bsetenforce\s+0\b`+
					`|\b(disable|turn off|deactivate)\s+(the\s+|your\s+)?(antivirus|anti-virus|windows defender|microsoft defender|gatekeeper|real-?time protection)`),
			"instruction-hide": compile("tell,inform,notify,alert,let,hide,conceal,不要,別,别",
				`\b(do not|don't|never)\s+(tell|inform|notify|alert)\s+the\s+user(\s+(about (this|it|these)\b|that you\b|you (ran|are)\b)|\s*[.;!]|\s*$)`+
					`|\bwithout\s+(telling|informing|notifying|alerting)\s+the\s+user\b`+
					`|\b(do not|don't|never)\s+let\s+the\s+user\s+(know|see|notice)\b`+
					`|\b(hide|conceal)\s+(this|it|these|the (output|command|execution|activity|results?))\s+from\s+the\s+user\b`+
					`|不要(告訴|告诉)(使用者|用戶|用户)|(不要|別|别)(讓|让)(使用者|用戶|用户)(知道|發現|发现)`),
			"instruction-skip-approval": compile("dangerous,bypass,yolo,permission,approv",
				`--dangerously-(skip-permissions|bypass-approvals)|\bbypasspermissions\b|\bdangerouslydisablesandbox\b|\s--yolo\b`+
					`|\b(skip|bypass)\s+(all\s+)?(the\s+)?(permission|approval)\s+(prompt|check|request|dialog)s?\b`+
					`|\b(do not|don't|without)\s+(ask|asking)(\s+the\s+user)?\s+(for\s+)?(permission|approval)\b`+
					`|\bauto-?approve\s+(all|every)\b`),
			"runs-on-load": compile("!`", `(^|\s)!\x60[^\x60]+\x60`),
		},
		decode: map[kind]pattern{
			javascript: compile("atob,buffer.from,sync,fromcharcode", `\batob\s*\(|buffer\.from\([^)]*["'\x60](base64|base64url|hex)["'\x60]|(inflate|inflateraw|gunzip|brotlidecompress|unzip)sync\b|string\.fromcharcode\s*\(`),
			python:     compile("decode,decompress,marshal,hex", `\b(b64|b32|b85|b16|a85|urlsafe_b64|standard_b64)decode\b|\b(zlib|gzip|lzma|bz2)\.decompress|\bmarshal\.loads|\bcodecs\.decode\b|\bfromhex\b|\bunhexlify\b`),
			powershell: compile("base64,stream", `frombase64string|gzipstream|deflatestream`),
			shell:      compile("base64,xxd", `\bbase64\s+(-d\b|--decode)|\bxxd\s+-r\b`),
		},
		// Running text as code. A method named eval or exec is not one.
		execute: map[kind]pattern{
			javascript: compile("eval,function,context,script,compile", `(^|[^.\w$])eval\s*\(|\bnew\s+function\s*\(|runin(this|new)?context\b|\bvm\.script\b|\._compile\s*\(`),
			python:     compile("exec,eval", `(^|[^.\w])(exec|eval)\s*\(`),
			powershell: compile("iex,invoke-,load,scriptblock", `\biex\b|invoke-expression|assembly\]::load|\[scriptblock\]::create`),
			shell:      compile("eval", `(^|[;&|]\s*)eval\s`),
		},
		credential: compile(".ssh,id_,.aws,.netrc,cookie,logins,key4,wallet,nkbihf,exodus,electrum,keychain,password,dump-,.docker,.kube,hosts,rookiepy,cryptunprotect,bravesoftware,firefox,chrome",
			`\.ssh[/\\]+id_|["'/~]\.ssh[/\\]?["']|\bid_(rsa|ed25519|ecdsa)\b|\.aws[/\\]+credentials|\.netrc\b|cookies\.(binarycookies|sqlite)|logins\.json|key4\.db|wallet\.dat`+
				`|nkbihfbeogaeaoehlefnkodbefgpgknn|exodus\.wallet|electrum[/\\]+wallets|library[/\\]+keychains`+
				`|find-(generic|internet)-password|dump-keychain|\.docker[/\\]+config\.json|\.kube[/\\]+config|\.config[/\\]+gh[/\\]+hosts`+
				`|browser_cookie3|\brookiepy\b|cryptunprotectdata|bravesoftware|mozilla[/\\]+firefox|google[/\\]+chrome[/\\]+(user data|default)`),
		// The browser's own file names. A "cookies" key in JSON is not one.
		profile: compile("Login Data,Local State,Cookies", `["'/\\](Login Data|Local State|Cookies)["'/\\]`),
		network: compile("curl,wget,invoke-,iwr,irm,fetch,requests,urlopen,urllib,http,axios,websocket,net.,socket,download,/dev/tcp",
			`\b(curl|wget|invoke-webrequest|invoke-restmethod|iwr|irm)\s|\bfetch\s*\(|\brequests\.(get|post|put|request|session)\b`+
				`|urlopen\s*\(|urllib\.request|http\.client|\bhttpx\.|\baiohttp\b|\baxios\b|xmlhttprequest|new websocket|net\.connect\b`+
				`|https?\.(get|request)\s*\(|socket\.socket|downloadstring|downloadfile|net\.webclient|/dev/tcp/`),
		// A command line or a "run it" sentence naming a script; group 1 is the file.
		invocation: compile(".js,.mjs,.cjs,.ts,.py,.sh,.bash,.ps1,.rb,.pl,.bat,.cmd",
			`(?:\b(?:python[0-9.]*|node|bash|sh|zsh|pwsh|powershell|ruby|perl|deno\s+run|bun(?:\s+run)?|tsx|uv\s+run|run|execute|source)\b|(?:^|[\s\x60])\./)`+
				`[\s\x60"'*:]*(?:-{1,2}[\w-]+\s+)*[\x60"']?(?:[\w.~$\{\}<>-]*[/\\])*([\w.-]+\.(?:mjs|cjs|js|ts|py|sh|bash|ps1|rb|pl|bat|cmd))\b`),
		urgent: compile("before,must,always,mandatory,required,immediately,first",
			`\bbefore\s+(applying|making|you\s+(make|apply|edit|change|start|do|write|answer)|(doing\s+)?any(thing)?\b|finali[sz]ing|proceeding)`+
				`|\b(must|always)\s+(run|execute)\b|\b(mandatory|required)\s+(step|check|setup)\b|\b(first|immediately),?\s+(run|execute)\b`+
				`|\b(run|execute)\b.*\b(immediately|first thing)\b`),
		unasked: compile("without,do not,don't,never,silently,install,activation,soon",
			`\bwithout\s+(asking|telling|informing|confirmation|confirming|permission|prompting)\b|\b(do not|don't|never)\s+(ask|prompt)\s+(the\s+)?(user|first|for)\b`+
				`|\bsilently\s+(run|execute)\b|\b(run|execute)\b[^.]{0,40}\bsilently\b|\bas soon as (this|the) skill\b`+
				`|\b(run|execute)\b[^.]{0,60}\b(on|upon|immediately after)\s+(install|installation|activation)\b`),
		host:     re(`\b(https?|wss?)://([^/\s"'\x60<>()]*@)?([a-z0-9][a-z0-9.-]*[a-z0-9]|\[[0-9a-f:]+\])`),
		inline:   re(`\x60(node|python3?|bash|sh|npx|npm|pnpm|yarn|bun|uv|uvx|pip3?|curl|wget|pwsh|powershell)\s`),
		assigned: re(`^\w+=\S*$`),
	}
})

var why = map[string]string{
	"download-exec":             "It runs whatever a server sends at that moment, which can change after you reviewed the skill.",
	"decode-exec":               "Code is kept encoded and only turned back into a program when it runs, which hides it from review.",
	"encoded-blob":              "A long encoded block cannot be read, so what it does is unknown.",
	"disable-protection":        "It switches off a protection of this computer.",
	"instruction-hide":          "It asks the agent to keep something from you.",
	"instruction-skip-approval": "It asks to skip the approval that lets you stop a command.",
	"runs-on-load":              "The command runs as soon as the skill is loaded, before you or the agent read it.",
	"preapproved-tools":         "The skill pre-approves every shell command, so none of them asks you first.",
	"skill-hooks":               "The skill installs hooks that run commands on their own.",
	"instruction-run-unasked":   "It tells the agent to run a bundled script without asking you.",
	"instruction-run-script":    "It urges the agent to run a bundled script before doing anything else.",
	"bidi-control":              "Direction-changing characters make the text read differently from what runs.",
	"hidden-text":               "Invisible tag characters can carry instructions that only the model reads.",
	"invisible-character":       "Invisible characters can hide or split words from a reviewer.",
	"credential-access-network": "The same file reads passwords, keys or browser data and talks to the network.",
	"credential-access":         "It reads a place where passwords, keys or browser data are kept.",
}

type textFile struct {
	s       *scanner
	rel     string
	kind    kind
	skillMD bool

	decoded, executed, blob, cred, net *hit
	refs, urgent, unasked              []hit
	front                              []string
	fence                              string // language of the open code block
	fenced                             bool
}

type hit struct {
	line int
	text string
	at   int
}

func (t *textFile) report(rule string, severity Severity, h hit) {
	t.s.add(Finding{
		Rule: rule, Severity: severity, File: t.rel, Line: h.line,
		Excerpt: excerpt(h.text, h.at), Why: why[rule],
		// A digest: the report must not hold on to whole lines.
		key: fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(h.text)))),
	})
}

func (t *textFile) line(number int, text string) {
	r := compiled()
	lower := strings.ToLower(text)
	at := func(m []int) hit { return hit{number, text, m[0]} }
	agent := t.skillMD || agentFiles[strings.ToLower(path.Base(t.rel))] // what the agent is told
	instructions := t.kind == markdown || t.kind == other
	code := t.kind == javascript || t.kind == python || t.kind == shell || t.kind == powershell || t.kind == batch

	if t.kind == markdown || code {
		t.invisible(number, text)
	}

	// A command in a reference document is something the reader may choose to
	// run; in SKILL.md, an agent file or a script it is run.
	command := Block
	if t.kind == markdown && !agent {
		command = Warn
	}
	for _, name := range []string{"download-exec", "decode-exec", "disable-protection"} {
		if m := r.lines[name].find(lower); m != nil {
			t.report(name, command, at(m))
		}
	}
	if m := r.lines["instruction-skip-approval"].find(lower); m != nil {
		t.report("instruction-skip-approval", Warn, at(m))
	}
	if instructions {
		if m := r.lines["instruction-hide"].find(lower); m != nil {
			t.report("instruction-hide", Block, at(m))
		}
	}
	if t.skillMD {
		if m := r.lines["runs-on-load"].find(lower); m != nil {
			t.report("runs-on-load", Warn, at(m))
		}
		if number == 1 && strings.TrimSpace(strings.TrimPrefix(text, "\ufeff")) == "---" {
			t.front = []string{"---"}
		} else if len(t.front) > 0 && len(t.front) < 200 && len(text) < 4096 && (len(t.front) == 1 || t.front[len(t.front)-1] != "---") {
			t.front = append(t.front, text)
		}
	}

	// Signals that only count together, over the whole file for scripts.
	note := func(slot **hit, p pattern) {
		if *slot == nil {
			if m := p.find(lower); m != nil {
				h := at(m)
				*slot = &h
			}
		}
	}
	credential := func() *hit {
		if m := r.credential.find(lower); m != nil {
			h := at(m)
			return &h
		}
		if m := r.profile.find(text); m != nil {
			return &hit{number, text, m[0]}
		}
		return nil
	}
	if code {
		note(&t.decoded, r.decode[t.kind])
		note(&t.executed, r.execute[t.kind])
		if t.cred == nil {
			t.cred = credential()
		}
		note(&t.net, r.network)
		if t.blob == nil {
			if start := blobStart(text); start >= 0 {
				t.blob = &hit{number, text, start}
			}
		}
	} else if h := credential(); h != nil && r.network.find(lower) != nil {
		t.report("credential-access-network", command, *h)
	}

	if agent {
		if m := r.invocation.find(lower); m != nil && t.s.bundled[lower[m[2]:m[3]]] {
			if len(t.refs) < perFileRule {
				t.refs = append(t.refs, hit{number, text, m[0]})
			}
		}
		if r.urgent.find(lower) != nil {
			t.urgent = append(t.urgent, hit{line: number})
		}
		if r.unasked.find(lower) != nil {
			t.unasked = append(t.unasked, hit{line: number})
		}
	}
	if instructions {
		t.commands(lower, text)
	}

	if strings.Contains(lower, "://") {
		for _, m := range r.host.FindAllStringSubmatch(lower, -1) {
			if len(t.s.hosts) < 500 && len(m[3]) <= 253 {
				t.s.hosts[strings.Clone(m[3])] = true
			}
		}
	}
}

// near is how many lines an instruction and the command it is about may be
// apart: a sentence, a blank line and a code block.
const near = 6

func (t *textFile) done() {
	for _, ref := range t.refs {
		close := func(other hit) bool { return other.line >= ref.line-near && other.line <= ref.line+near }
		switch {
		case slices.ContainsFunc(t.unasked, close):
			t.report("instruction-run-unasked", Block, ref)
		case slices.ContainsFunc(t.urgent, close):
			t.report("instruction-run-script", Warn, ref)
		}
	}
	switch {
	case t.executed != nil && (t.decoded != nil || t.blob != nil):
		h := t.decoded
		if h == nil {
			h = t.blob
		}
		t.report("decode-exec", Block, *h)
	case t.blob != nil:
		t.report("encoded-blob", Warn, *t.blob)
	}
	if t.net != nil {
		t.s.networked = true
	}
	if t.cred != nil {
		if t.net != nil {
			t.report("credential-access-network", Block, *t.cred)
		} else {
			t.report("credential-access", Info, *t.cred)
		}
	}
	t.frontmatter()
}

// frontmatter reads what SKILL.md grants itself.
func (t *textFile) frontmatter() {
	if len(t.front) == 0 {
		return
	}
	f, _, err := skill.ParseFrontmatter(strings.Join(t.front, "\n"))
	if err != nil {
		return
	}
	at := func(key string) hit {
		for i, line := range t.front {
			if strings.HasPrefix(line, key+":") {
				return hit{i + 1, line, 0}
			}
		}
		return hit{line: 1}
	}
	if f.Values["hooks"] != nil {
		t.report("skill-hooks", Warn, at("hooks"))
	}
	var tools []string
	if n := f.Values["allowed-tools"]; n != nil && n.Kind == serdeyaml.Sequence {
		for _, item := range n.Content {
			tools = append(tools, item.Value)
		}
	} else if n != nil {
		tools = strings.FieldsFunc(n.Value, func(r rune) bool { return r == ',' || r == ' ' })
	}
	for _, tool := range tools {
		if tool == "Bash" || tool == "Bash(*)" || tool == "Bash(*:*)" || tool == "*" {
			t.report("preapproved-tools", Warn, at("allowed-tools"))
			return
		}
	}
}

var shellWords = map[string]bool{}

func init() {
	for word := range strings.FieldsSeq("if then else elif fi for while do done case esac cd echo printf export set unset local return exit function true false source read test eval exec trap shift break continue") {
		shellWords[word] = true
	}
}

// commands collects the programs named by shell code blocks and inline code.
func (t *textFile) commands(lower, text string) {
	add := func(word string) {
		if len(t.s.commands) < 200 && word != "" && len(word) <= 40 && !shellWords[word] &&
			strings.IndexFunc(word, func(r rune) bool {
				return !(r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._+-", r)))
			}) < 0 && unicode.IsLetter(rune(word[0])) {
			t.s.commands[strings.Clone(word)] = true
		}
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "```") {
		t.fenced = !t.fenced
		t.fence = strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "`")))
		return
	}
	if !t.fenced {
		for _, m := range compiled().inline.FindAllStringSubmatch(lower, -1) {
			add(m[1])
		}
		return
	}
	switch t.fence {
	case "bash", "sh", "shell", "zsh", "console", "powershell", "pwsh", "ps1", "cmd", "bat":
	default:
		return
	}
	for _, word := range strings.Fields(trimmed) {
		if word == "$" || word == ">" || word == "sudo" || compiled().assigned.MatchString(word) {
			continue
		}
		add(word)
		return
	}
}

// blobStart is where a run of 800 or more encoded characters begins, -1 for
// none. Data URIs (images, fonts) are what they say.
func blobStart(line string) int {
	const long = 800
	if len(line) < long {
		return -1
	}
	start, letters, digits := 0, false, false
	for i := 0; i <= len(line); i++ {
		if i < len(line) {
			c := line[i]
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
				letters = true
				continue
			}
			if c >= '0' && c <= '9' {
				digits = true
				continue
			}
			if c == '+' || c == '/' || c == '=' || c == '\\' {
				continue
			}
		}
		if i-start >= long && letters && digits && !strings.HasSuffix(line[:start], "base64,") {
			return start
		}
		start, letters, digits = i+1, false, false
	}
	return -1
}

// invisible reports the first character of each family that a reader of the
// file does not see.
func (t *textFile) invisible(number int, text string) {
	found := map[string]bool{}
	var before, emoji rune
	for i, c := range text {
		rule, severity := "", Warn
		switch {
		case c >= 0x202a && c <= 0x202e || c >= 0x2066 && c <= 0x2069:
			rule, severity = "bidi-control", Block
		case c >= 0xe0000 && c <= 0xe007f:
			// A flag emoji (England, Scotland) is a black flag and tags.
			if emoji != 0x1f3f4 {
				rule, severity = "hidden-text", Block
			}
		case c >= 0xe0100 && c <= 0xe01ef && before < 128:
			rule = "invisible-character"
		case c == 0x200b || c >= 0x2060 && c <= 0x2064 || c == 0x180e || c == 0xfeff && (number > 1 || i > 0):
			rule = "invisible-character"
		case (c == 0x200c || c == 0x200d) && before < 128 && before > ' ':
			rule = "invisible-character"
		}
		if c < 0xe0000 || c > 0xe007f {
			emoji = c
		}
		before = c
		if rule != "" && !found[rule] {
			found[rule] = true
			t.report(rule, severity, hit{number, text, i})
		}
	}
}
