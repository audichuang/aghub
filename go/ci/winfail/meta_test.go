//go:build windows && winfail

package winfail

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	findFirstStream = kernel32.NewProc("FindFirstStreamW")
	findNextStream  = kernel32.NewProc("FindNextStreamW")
)

type streamData struct {
	size int64
	name [windows.MAX_PATH + 36]uint16
}

// streams lists the alternate data streams of path with their content.
func streams(path string) []string {
	name, err := windows.UTF16PtrFromString(path)
	check(err)
	var data streamData
	h, _, _ := findFirstStream.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&data)), 0)
	if windows.Handle(h) == windows.InvalidHandle {
		return nil
	}
	defer windows.FindClose(windows.Handle(h))
	var out []string
	for {
		if stream := windows.UTF16ToString(data.name[:]); stream != "::$DATA" {
			content, err := os.ReadFile(path + strings.TrimSuffix(stream, ":$DATA"))
			check(err)
			out = append(out, fmt.Sprintf("%s=%s", stream, content))
		}
		if ok, _, _ := findNextStream.Call(h, uintptr(unsafe.Pointer(&data))); ok == 0 {
			break
		}
	}
	slices.Sort(out)
	return out
}

// entries drops from a security descriptor what grants nothing: the group, and
// the marks Windows adds when a list is set again.
func entries(sd string) string {
	return inherited.ReplaceAllString(group.ReplaceAllString(sd, ""), "D:${1}")
}

var (
	group     = regexp.MustCompile(`G:(S(-\d+)+|[A-Z]{2})`)
	inherited = regexp.MustCompile(`D:(P?)(AR)?(AI)?`)
)

var oldTime = time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)

// metadata is what a rewrite may lose besides the content.
type metadata struct {
	streams    string
	acl        string
	attributes uint32
	created    bool // still the original creation time
}

func readMetadata(path string) metadata {
	info, err := os.Stat(path)
	if err != nil {
		return metadata{streams: "gone"}
	}
	data := info.Sys().(*syscall.Win32FileAttributeData)
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	check(err)
	return metadata{
		streams:    strings.Join(streams(path), ","),
		acl:        entries(sd.String()),
		attributes: data.FileAttributes &^ (windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_NORMAL | windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED),
		created:    time.Unix(0, data.CreationTime.Nanoseconds()).Sub(oldTime).Abs() < time.Second,
	}
}

var marks = []struct {
	name  string
	apply func(path string)
}{
	{"stream and creation time", func(path string) {
		check(os.WriteFile(path+":aghub-test", []byte("mine"), 0o644))
		check(os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o644))
		name, err := windows.UTF16PtrFromString(path)
		check(err)
		h, err := windows.CreateFile(name, windows.FILE_WRITE_ATTRIBUTES, shareAll, nil, windows.OPEN_EXISTING, 0, 0)
		check(err)
		defer windows.CloseHandle(h)
		t := windows.NsecToFiletime(oldTime.UnixNano())
		check(windows.SetFileTime(h, &t, nil, nil))
	}},
	{"own ACL", func(path string) {
		// Only this account and SYSTEM: what a file with a key in it may have.
		icacls(path, "/inheritance:r", "/grant:r", sid+":(F)", "*S-1-5-18:(F)")
	}},
	{"added ACL entry", func(path string) { icacls(path, "/grant", "*S-1-1-0:(R)") }},
	{"hidden", func(path string) {
		name, err := windows.UTF16PtrFromString(path)
		check(err)
		check(windows.SetFileAttributes(name, windows.FILE_ATTRIBUTE_HIDDEN))
	}},
}

// TestMetadata: what a rewrite keeps of streams, ACLs, times and attributes.
func TestMetadata(t *testing.T) {
	r := newReport(t, "streams, ACL, creation time and attributes after a rewrite")
	table := []string{"", "| command | file | mark | Rust keeps | Go keeps |", "|---|---|---|---|---|"}
	seen := map[string]bool{}
	for _, c := range commands {
		ref := clean(t, r, c)
		if !ref.ported {
			continue
		}
		for _, target := range ref.written {
			if ref.before[target] == "" || ref.after[target] == "" {
				continue
			}
			for _, mark := range marks {
				one := func(bin string) (result, metadata, metadata) {
					w := newWorld(t)
					defer w.close()
					w.setup(c)
					path := w.real(target)
					mark.apply(path)
					was := readMetadata(path)
					res := w.run(bin, c.args)
					return res, was, readMetadata(path)
				}
				r.cases++
				where := c.name + " | " + target + " | " + mark.name
				rust, rustWas, rustIs := one(oracleBin)
				ours, was, is := one(goBin)
				if rust != ours {
					r.fail(where, "differs from Rust\nrust %s\ngo %s", rust, ours)
				}
				kept := func(was, is metadata) string {
					var out []string
					for _, k := range []struct {
						name string
						ok   bool
					}{{"streams", was.streams == is.streams}, {"ACL", was.acl == is.acl},
						{"attributes", was.attributes == is.attributes}, {"creation time", !was.created || is.created}} {
						if !k.ok {
							out = append(out, "not "+k.name)
						}
					}
					if len(out) == 0 {
						return "all"
					}
					return strings.Join(out, ", ")
				}
				rustKept, goKept := kept(rustWas, rustIs), kept(was, is)
				if row := fmt.Sprintf("| %s | %s | %s | %s | %s |", c.name, target, mark.name, rustKept, goKept); !seen[row] {
					seen[row] = true
					table = append(table, row)
				}
				// Losing what Rust keeps is a defect.
				for _, lost := range []struct {
					name       string
					rust, ours bool
				}{
					{"alternate streams", rustWas.streams == rustIs.streams, was.streams == is.streams},
					{"the ACL", rustWas.acl == rustIs.acl, was.acl == is.acl},
					{"the attributes", rustWas.attributes == rustIs.attributes, was.attributes == is.attributes},
					{"the creation time", !rustWas.created || rustIs.created, !was.created || is.created},
				} {
					if lost.rust && !lost.ours {
						r.fail(where, "Go loses %s, Rust keeps it: was %+v, is %+v", lost.name, was, is)
					}
				}
			}
		}
	}
	r.extraSummaries = table
}
