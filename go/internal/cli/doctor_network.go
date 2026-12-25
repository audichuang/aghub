package cli

// `doctor --network`: which of the ways to fetch skills this network allows.

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"runtime"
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

	interceptor string
}

type networkReport struct {
	Proxy networkProxy `json:"proxy"`
	// Interceptor is the company authority that signs what comes from the web.
	Interceptor string         `json:"interceptor,omitempty"`
	Routes      []networkRoute `json:"routes"`
	Advice      []string       `json:"advice"`
}

func httpRoute(route, method, address, token string, detail func(git.Answer) string) networkRoute {
	row := networkRoute{Route: route, URL: address}
	answer, err := git.Probe(method, address, token)
	row.interceptor = answer.Interceptor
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

	// Git's own refusal does not count: it cannot sign in where aghub can.
	refused := slices.ContainsFunc(routes, func(r networkRoute) bool {
		return !r.OK && r.Route != "git-https" && (strings.Contains(r.Detail, "407") || strings.Contains(r.Detail, "Proxy Authentication"))
	})
	if address != nil {
		proxy.AuthSchemes = git.ProxyAuthSchemes(address, "github.com:443")
	}
	report := networkReport{Proxy: proxy, Routes: routes, Advice: networkAdvice(proxy, routes, refused)}
	for _, r := range routes {
		report.Interceptor = cmp.Or(report.Interceptor, r.interceptor)
	}
	if report.Interceptor != "" {
		report.Advice = append(report.Advice, "Secure connections are opened on the way and signed again by '"+report.Interceptor+
			"', which this computer trusts.")
	}
	return report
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
	asks := func(scheme string) bool {
		return slices.ContainsFunc(proxy.AuthSchemes, func(s string) bool { return strings.EqualFold(s, scheme) })
	}
	signIn, windows := asks("NTLM") || asks("Negotiate"), runtime.GOOS == "windows"
	switch {
	case signIn && !refused && windows:
		out = append(out, "The proxy asks for a sign-in ("+strings.Join(proxy.AuthSchemes, ", ")+"): aghub signs in as the logged-in Windows user.")
	case signIn && !asks("Basic") && windows:
		out = append(out, "The proxy asks for NTLM or Kerberos sign-in and did not accept the logged-in Windows user"+
			": point HTTPS_PROXY at a local helper that signs in (px, cntlm), or import ZIPs by hand.")
	case signIn && !asks("Basic"):
		out = append(out, "The proxy asks for NTLM or Kerberos sign-in, which aghub does not support: "+
			"point HTTPS_PROXY at a local helper that does (px, cntlm), or import ZIPs by hand.")
	case refused:
		out = append(out, "The proxy asks for a password: set HTTPS_PROXY=http://<user>:<password>@<host>:<port>.")
	}
	if proxy.PACURL != "" && proxy.Source != "environment" {
		target, _ := url.Parse(probeRepository)
		switch err := git.PACFailure(target); {
		case err == nil:
			out = append(out, "The system uses an automatic configuration script (PAC), which aghub follows.")
		case errors.Is(err, git.ErrPACUnsupported):
			out = append(out, "The system uses an automatic configuration script (PAC), which aghub does not read: "+
				"set HTTPS_PROXY to the proxy it picks.")
		default:
			out = append(out, "The system uses an automatic configuration script (PAC), which could not be used ("+err.Error()+"): "+
				"set HTTPS_PROXY to the proxy it picks.")
		}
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
