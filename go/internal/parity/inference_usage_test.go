package parity

import (
	"regexp"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// The usage errors of the inference commands, in clap's words. A line that
// carries a key cannot get as far as storing it: each is a usage error, or names
// a provider that is refused first. SECRET must never come back.
// Lines where clap quotes a word it did not expect are in TestInferenceMaskedWords.
func TestInferenceUsageErrors(t *testing.T) {
	for _, text := range strings.Split(`inference add
inference -- list
inference add --latin-name A
inference add --preset p --model m --latin-name A
inference add --format
inference add --format=
inference add --format grpc --latin-name
inference add --format grpc --latin-name A
inference add --latin-name A --latin-name B
inference add --json=1
inference add --preset p --json=1
inference add --preset p --preset q
inference add --api-key SECRET\xff
inference add --api-key=SECRET\xff
inference add --api-key SECRET --api-key SECRET2
inference add --api-key -SECRET
inference add --latin-name A -x
inference update --latin-name A
inference update
inference update x --display-name -x
inference update x --display-name \xff
inference update x --format grpc
inference update x --format=
inference update \xff
inference get \xff
inference add --api-key=\xff\xfe --\xff
-a \xff inference list
inference list --json=\xff
inference update x --yes
inference delete
inference delete x --yes=1
inference delete x -yy
inference delete -y
inference --json
inference add -hx --bogus
inference update -- -x -y
inference
inference --
inference add --help=1
inference add --preset p --help=1
inference update x --help=1
inference update x --preset p --json=1
inference update --preset p x --json=1
inference update x --display-name -g
inference update x --display-name
inference update x --latin-name --
inference update --latin-name -- x
inference update x --format grpc --format anthropic
inference add --format grpc -g -g
inference add --format grpc -h
inference add --latin-name \xff --help
inference add --latin-name \xff --version
inference add --api-key
inference add --api-key --json
inference add --api-key=SECRET --json=1
inference add --model=\xff
inference add --api-key SECRET\xff --format grpc
inference add --latin-name A --display-name d --format anthropic
inference add --latin-name A --display-name d --format anthropic --api-base-url u --api-key k -g -g
inference add --latin-name A --display-name d --format anthropic --api-base-url u --api-key k --yes
inference add --latin-name A --display-name d --format anthropic --api-base-url u --api-key SECRET\xff
inference update x --api-key SECRET\xff
inference update x --api-key=SECRET\xff
inference add --api-key SECRET\xe2\x82
inference key
inference key -x
-a a -a b inference
-a a -a b inference list
-a a -a b inference add
-a a -a b inference --json
-a= inference list
inference list -a=
inference list -ga= --json
inference -ga claude list
-ga claude inference list
-a \xff inference add
-a inference inference list
--bogus inference list
--versio inference list
--json=1 inference list
bogus inference
-V inference
--version inference --bogus
inference --version
inference list -V
inference get --yes x
inference --yes delete x
inference --latin-name x add
inference get -hx
inference get x -h
plugin inference`, "\n") {
		checkUsage(t, text, usageArgs(text), secret)
	}
	for _, args := range [][]string{
		{"inference", "add", "--format", ""},
		{"inference", "update", "x", "--format", ""},
		{"inference", ""},
		{"inference", "add", ""},
		{"inference", "get", "", ""},
		{"inference", "add", "--format", "a\n\nUsage: aghub-cli inference add"},
	} {
		checkUsage(t, strings.Join(args, " "), args, secret)
	}
}

// quoted is the word clap names in "unexpected argument" and "unrecognized
// subcommand".
var quoted = regexp.MustCompile(`(?:unexpected argument|unrecognized subcommand) '(.*?)'`)

// An intentional difference from the Rust build, which quotes whatever it did
// not expect: under `inference` that may be a mistyped API key, so the Go build
// prints *** there and keeps the rest of the oracle's text.
func TestInferenceMaskedWords(t *testing.T) {
	for _, text := range strings.Split(`inference add --preset p --bogus
inference add --latin-name A --bogus
inference add --bogus
inference add --api-ke k
inference add --forma
inference add --format grpc --bogus
inference add --model a --model b x
inference add x
inference add --json --api-key SECRET\xff --bogus
inference add --api-key --SECRET
inference add --latin-name A --display-name d --format anthropic --api-base-url u --bogus
inference add --display-name d --latin-name A --json --bogus
inference update x --bogus
inference update \xff --bogus
inference \xff
inference --\xff
inference -\xff
inference add -\xff
inference lis
inference update x -- y
inference update --form x
inference update x y
inference update x --format grpc y
inference add --format grpc x
inference add --api-key SECRET SECRET2
inference add --apikey=SECRET
inference add --apikey SECRET
inference add --mode x
inference add --models x
inference add -\xffab
inference add -g\xffab
inference -- lis
inference l
inference help bogus
inference help \xff
help inference bogus
inference help help x
inference list x
inference list --bogus
inference key x y
-a \xff inference bogus
inference delete x --ye
inference update x --latin-name plugin --bogus
inference get x y -h
inference add -- --api-key=SECRET
inference get a b
inference list x
inference add x --latin-name a --display-name b --format anthropic --api-base-url c
inference help --api-key=SECRET
inference add SECRET
inference SECRET
inference get x SECRET
inference get --SECRET
inference add --api-key-SECRET`, "\n") {
		t.Run(text, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.Contains(text, `\x`) {
				return // Windows arguments are UTF-16
			}
			want, got := bothUsage(t, usageArgs(text))
			m := quoted.FindStringSubmatch(want.stderr)
			if m == nil {
				t.Fatalf("the oracle quoted no word: %s", want.stderr)
			}
			want.stderr = strings.NewReplacer("'"+m[1]+"'", "'***'", "'-- "+m[1]+"'", "'-- ***'").Replace(want.stderr)
			if got != want {
				t.Errorf("exit %d, oracle %d\n--- want stderr\n%s--- go stderr\n%s", got.code, want.code, want.stderr, got.stderr)
			}
			if strings.Contains(got.stdout+got.stderr, secret) {
				t.Error("printed the key")
			}
		})
	}
}

const secret = "sk-LEAKME"

func usageArgs(text string) []string {
	return line(strings.NewReplacer("SECRET", secret, `\xff`, "\xff", `\xe2\x82`, "\xe2\x82", `\xfe`, "\xfe").Replace(text))
}

func bothUsage(t *testing.T, args []string) (want, got result) {
	base := tempBase(t)
	one := func(name, bin string) result {
		s := newSandbox(t, base, name)
		r := s.exec(bin, args...)
		s.wipe()
		// clap names the binary after the file it runs as.
		r.stderr = strings.ReplaceAll(s.normalize(r.stderr), "aghub-cli.exe", "aghub-cli")
		return r
	}
	return one("o", oracleBin), one("g", goBin)
}

func checkUsage(t *testing.T, name string, args []string, secret string) {
	t.Run(name, func(t *testing.T) {
		if runtime.GOOS == "windows" && !utf8.ValidString(strings.Join(args, "")) {
			return // Windows arguments are UTF-16
		}
		want, got := bothUsage(t, args)
		if got != want {
			t.Errorf("%q: exit %d, oracle %d\n--- oracle stderr\n%s--- go stderr\n%s--- stdout\n%q %q",
				args, got.code, want.code, want.stderr, got.stderr, want.stdout, got.stdout)
		}
		if strings.Contains(got.stdout+got.stderr, secret) && !strings.Contains(want.stderr, secret) {
			t.Errorf("%q printed the key", args)
		}
	})
}
