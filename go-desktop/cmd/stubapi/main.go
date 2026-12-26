// Command stubapi serves the recorded aghub-api answers on loopback, or puts
// the same states in front of a running aghub-api with -upstream.
package main

import (
	"flag"
	"log"
	"net/http"
	"net/url"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8899", "listen address")
	var o stub.Options
	flag.BoolVar(&o.Empty, "empty", false, "no skill installed")
	flag.StringVar(&o.Page, "page", "", "page whose routes -fail and -delay reach")
	flag.BoolVar(&o.Fail, "fail", false, "skill list and the page's routes answer 500")
	flag.DurationVar(&o.Delay, "delay", 0, "hold back the skill list, the locks and the page's routes")
	flag.Func("upstream", "aghub-api to forward to, as http://127.0.0.1:port", func(v string) (err error) {
		o.Upstream, err = url.Parse(v)
		return err
	})
	flag.StringVar(&o.Outdated, "outdated", "", "skill to report as updatable (with -upstream)")
	flag.Parse()
	log.Fatal(http.ListenAndServe(*addr, stub.New(o)))
}
