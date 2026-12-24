// Command stubapi serves the recorded aghub-api answers on loopback.
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8899", "listen address")
	var o stub.Options
	flag.BoolVar(&o.Empty, "empty", false, "no skill installed")
	flag.BoolVar(&o.Fail, "fail", false, "skill list answers 500")
	flag.DurationVar(&o.Delay, "delay", 0, "hold back the skill list and locks")
	flag.Parse()
	log.Fatal(http.ListenAndServe(*addr, stub.New(o)))
}
