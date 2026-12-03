// Command cic-primitive-eval is the process boundary of the Go evaluator (protocol cic-engine-eval/1, see package evalcli):
// one request on standard input, one response on standard output, a documented exit code.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/CentralInfraCore/cic-primitive-engine/go/evalcli"
)

// main parses the flags and runs one request.
func main() {
	version := flag.Bool("version", false, "print the program identity and protocol as JSON and exit")
	protocol := flag.Int("protocol", evalcli.Protocol, "the protocol number the caller expects")
	maxReq := flag.Int64("max-request-bytes", evalcli.DefaultMaxRequestBytes, "reject a request larger than this")
	flag.Parse()
	if *version {
		b, _ := json.Marshal(struct {
			evalcli.Identity
			Protocol int `json:"protocol"`
		}{evalcli.Self(), evalcli.Protocol})
		fmt.Println(string(b))
		return
	}
	if *protocol != evalcli.Protocol || flag.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: cic-primitive-eval [--protocol %d] [--max-request-bytes N] < request.json\n", evalcli.Protocol)
		os.Exit(evalcli.ExitUsage)
	}
	os.Exit(evalcli.Run(os.Stdin, os.Stdout, evalcli.Options{MaxRequestBytes: *maxReq}))
}
