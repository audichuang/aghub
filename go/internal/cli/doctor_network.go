package cli

// `doctor --network`: which of the ways to fetch skills this network allows.

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
)

// probeRepository is a public repository with releases.
const probeRepository = "https://github.com/audichuang/aghub"

type networkProxy struct {
	Source      string   `json:"source"` // "environment", "system" or "none"
	URL         string   `json:"url,omitempty"`
	PACURL      string   `json:"pacUrl,omitempty"`
	AuthSchemes []string `json:"authSchemes,omitempty"` // what a refusing proxy asked for
}

type networkRoute struct {
	Route  string `json:"route"` // github-api, git-https, zip-download, release-download
	OK     bool   `json:"ok"`
	URL    string `json:"url"`
	Detail string `json:"detail"`
}

type networkReport struct {
	Proxy  networkProxy   `json:"proxy"`
	Routes []networkRoute `json:"routes"`
	Advice []string       `json:"advice"`
}

func httpRoute(route, method, address, token string, detail func(git.Answer) string) networkRoute {
	row := networkRoute{Route: route, URL: address}
	answer, err := git.Probe(method, address, token)
	switch {
	case err != nil:
		row.Detail = err.Error()
	case answer.Status < 200 || answer.Status >= 300:
		row.Detail = fmt.Sprintf("HTTP %d from %s", answer.Status, answer.Host)
	default:
		row.OK, row.Detail = true, detail(answer)
	}
	return row
}

// proxyInUse is the proxy the downloads go through, also unmasked for probing.
func proxyInUse() (networkProxy, *url.URL) {
	req, _ := http.NewRequest(http.MethodGet, probeRepository, nil)
	address, err := git.Proxy(req)
	system := git.ReadSystemProxy()
	out := networkProxy{Source: "none", PACURL: system.PAC}
	switch {
	case git.EnvProxy() != "":
		out.Source, out.URL = "environment", git.MaskProxy(git.EnvProxy())
	case err == nil && address != nil:
		out.Source, out.URL = "system", git.MaskProxy(address.String())
	}
	return out, address
}

func diagnoseNetwork() networkReport {
	proxy, address := proxyInUse()
	routes := make([]networkRoute, 4)
	probes := []func() networkRoute{
		func() networkRoute {
			return httpRoute("github-api", http.MethodGet, "https://api.github.com/rate_limit", os.Getenv("GITHUB_TOKEN"),
				func(a git.Answer) string {
					if left := a.Headers.Get("x-ratelimit-remaining"); left != "" {
						return left + " requests left this hour"
					}
					return "reachable"
				})
		},
		func() networkRoute {
			row := networkRoute{Route: "git-https", URL: probeRepository + ".git", OK: true, Detail: "git ls-remote works"}
			if err := git.ProbeGit(row.URL); err != nil {
				row.OK, row.Detail = false, err.Error()
				if strings.Contains(row.Detail, "executable file not found") {
					row.Detail = "git is not installed (not on PATH)"
				}
			}
			return row
		},
		func() networkRoute {
			return httpRoute("zip-download", http.MethodHead, probeRepository+"/archive/HEAD.zip", "",
				func(a git.Answer) string { return "served by " + a.Host })
		},
		func() networkRoute {
			return httpRoute("release-download", http.MethodHead, probeRepository+"/releases/latest/download/latest.json", "",
				func(a git.Answer) string { return "served by " + a.Host })
		},
	}
	var wg sync.WaitGroup
	for i, probe := range probes {
		wg.Go(func() { routes[i] = probe() })
	}
	wg.Wait()

	refused := slices.ContainsFunc(routes, func(r networkRoute) bool {
		return !r.OK && (strings.Contains(r.Detail, "407") || strings.Contains(r.Detail, "Proxy Authentication"))
	})
	if refused && address != nil {
		proxy.AuthSchemes = git.ProxyAuthSchemes(address, "github.com:443")
	}
	return networkReport{proxy, routes, networkAdvice(proxy, routes, refused)}
}

// networkAdvice ends the report: the route aghub will take, or what to run.
func networkAdvice(proxy networkProxy, routes []networkRoute, refused bool) []string {
	api, gitOK, zip := routes[0].OK, routes[1].OK, routes[2].OK
	var out []string
	switch {
	case api && gitOK:
		out = append(out, "aghub will use the GitHub API, then git.")
	case gitOK:
		out = append(out, "aghub will use git.")
	case zip && api:
		out = append(out, "aghub will use the GitHub API, and the ZIP download where it would have used git. Nothing to do.")
	case zip:
		out = append(out, "aghub will use the ZIP download automatically. Nothing to do.")
	default:
		if api {
			out = append(out, "Only the GitHub API answers, which serves small downloads within its hourly quota.")
		}
		out = append(out, "Download the repository ZIP in a browser (https://github.com/<owner>/<repo>/archive/HEAD.zip), then run:\n"+
			"  aghub-cli <-g|-p> source sync <owner>/<repo> --archive <file.zip> --install-missing --yes")
	}
	unsupported := slices.ContainsFunc(proxy.AuthSchemes, func(s string) bool {
		return strings.EqualFold(s, "NTLM") || strings.EqualFold(s, "Negotiate")
	}) && !slices.ContainsFunc(proxy.AuthSchemes, func(s string) bool { return strings.EqualFold(s, "Basic") })
	switch {
	case unsupported:
		out = append(out, "The proxy asks for NTLM or Kerberos sign-in, which aghub does not support: "+
			"point HTTPS_PROXY at a local helper that does (px, cntlm), or import ZIPs by hand.")
	case refused:
		out = append(out, "The proxy asks for a password: set HTTPS_PROXY=http://<user>:<password>@<host>:<port>.")
	}
	if proxy.PACURL != "" && proxy.Source != "environment" {
		out = append(out, "The system uses an automatic configuration script (PAC), which aghub does not read: "+
			"set HTTPS_PROXY to the proxy it picks.")
	}
	return out
}

func doctorNetwork(c *Context) error {
	report := diagnoseNetwork()
	if c.JSON {
		return output.JSON(c.Stdout, report)
	}
	line := "Proxy: none"
	if report.Proxy.URL != "" {
		line = "Proxy: " + report.Proxy.URL + " (" + report.Proxy.Source + " settings)"
	}
	if report.Proxy.PACURL != "" {
		line += "; PAC script configured: " + git.MaskProxy(report.Proxy.PACURL)
	}
	table := [][]string{{"ROUTE", "STATUS", "DETAIL"}}
	for _, r := range report.Routes {
		status := "failed"
		if r.OK {
			status = "ok"
		}
		table = append(table, []string{r.Route, status, strings.Join(strings.Fields(r.Detail), " ")})
	}
	_, err := fmt.Fprintf(c.Stdout, "%s\n%s\n%s\n", line, output.Table(table), strings.Join(report.Advice, "\n"))
	return err
}
