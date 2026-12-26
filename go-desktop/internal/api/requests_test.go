package api

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

type recorded struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query"`
	Body    any               `json:"body"`
	Forward string            `json:"forward"`
	Reply   any               `json:"reply"`
}

// Each case of testdata/requests.golden is what api.ts sent for one intent
// (gen/requests.mjs, which fails when a method of api.ts has no case); the same
// intent through the Go client must send the same.
func TestRequestsMatchTheReactClient(t *testing.T) {
	raw, err := os.ReadFile("testdata/requests.golden")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Method   string     `json:"method"`
		Args     []any      `json:"args"`
		Requests []recorded `json:"requests"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sent, want []recorded
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := recorded{Method: r.Method, Path: r.URL.EscapedPath()[len("/api/v1/"):], Query: map[string]string{}, Forward: r.Header.Get(ForwardTokensHeader)}
		for k, v := range r.URL.Query() {
			got.Query[k] = v[0]
		}
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			if err := json.Unmarshal(b, &got.Body); err != nil {
				t.Errorf("%s %s sent %s: %v", r.Method, r.URL, b, err)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if n := len(sent); n < len(want) {
			got.Reply = want[n].Reply
		}
		sent = append(sent, got)
		w.Header().Set("Content-Type", "application/json")
		reply, _ := json.Marshal(got.Reply)
		w.Write(reply)
	}))
	defer server.Close()
	client := reflect.ValueOf(New(server.URL + "/api/v1"))

	for i, c := range cases {
		method := client.MethodByName(c.Method)
		if !method.IsValid() {
			t.Errorf("case %d: no method %s", i, c.Method)
			continue
		}
		in := []reflect.Value{reflect.ValueOf(context.Background())}
		for j, arg := range c.Args {
			b, _ := json.Marshal(arg)
			v := reflect.New(method.Type().In(j + 1))
			if arg != nil {
				if err := json.Unmarshal(b, v.Interface(), json.RejectUnknownMembers(true)); err != nil {
					t.Fatalf("case %d %s: argument %s: %v", i, c.Method, b, err)
				}
			}
			in = append(in, v.Elem())
		}
		sent, want = []recorded{}, c.Requests
		// The replies are stubs, so decoding one may well fail.
		method.Call(in)
		if c.Method == "UninstallPlugins" { // sends all at once
			for _, list := range [][]recorded{sent, want} {
				slices.SortFunc(list, func(a, b recorded) int { return strings.Compare(fmt.Sprint(a.Body), fmt.Sprint(b.Body)) })
			}
		}
		if !reflect.DeepEqual(sent, want) {
			got, _ := json.Marshal(sent, json.Deterministic(true))
			expected, _ := json.Marshal(want, json.Deterministic(true))
			t.Errorf("case %d %s\n got %s\nwant %s", i, c.Method, got, expected)
		}
	}
}
