// Command o-json-v3 is a dual-host modal JSON/JSONL workspace built on ofam.dev/ochazuke-v3.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"ofam.dev/o-json-v3/app"
	ochazuke "ofam.dev/ochazuke-v3"
)

const scratchJSON = `{
  "orders": [
    {"id": "ORD-1", "status": "paid",   "total": 120, "coupon": "SAVE10", "meta": {"region": "us"}},
    {"id": "ORD-2", "status": "failed", "total": 45,  "coupon": null,     "meta": {"region": "eu"}},
    {"id": "ORD-3", "status": "paid",   "total": 310, "coupon": "",       "meta": {"region": "us"}},
    {"id": "ORD-4", "status": "paid",   "total": 88,  "coupon": "VIP",    "meta": {"region": "ap"}}
  ]
}
`

func main() {
	brightAPI := flag.Bool("bright-api", false, "serve Wave 4 Bright Extension Page JSON-RPC over stdio")
	jsonl := flag.Bool("jsonl", false, "parse input as JSON Lines")
	flag.Parse()

	path := ""
	raw := scratchJSON
	if flag.NArg() > 0 {
		path = flag.Arg(0)
		b, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				raw = "{}\n"
			} else {
				fmt.Fprintf(os.Stderr, "o-json-v3: %v\n", err)
				os.Exit(1)
			}
		} else {
			raw = string(b)
		}
		if strings.HasSuffix(strings.ToLower(path), ".jsonl") {
			*jsonl = true
		}
	} else if stat, err := os.Stdin.Stat(); err == nil && (stat.Mode()&os.ModeCharDevice) == 0 {
		b, err := io.ReadAll(os.Stdin)
		if err == nil && len(b) > 0 {
			raw = string(b)
		}
	}

	ws := app.New(path, raw, *jsonl)
	ctx := context.Background()
	var err error
	if *brightAPI {
		err = ochazuke.ServeBright(ctx, ws, os.Stdin, os.Stdout)
	} else {
		err = ochazuke.RunStandalone(ctx, ws, ochazuke.RunOptions{Mouse: true})
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "o-json-v3: %v\n", err)
		os.Exit(1)
	}
}
