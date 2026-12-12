// Command gencodes writes codes_gen.go from codes.txt (see codes/generate.go).
package main

import (
	"flag"
	"log"
	"os"

	"example.com/shop/tools/codegen"
)

func main() {
	in := flag.String("in", "codes.txt", "the codes file")
	out := flag.String("out", "codes_gen.go", "the Go file to write")
	flag.Parse()
	src, err := os.ReadFile(*in)
	if err != nil {
		log.Fatal(err)
	}
	code, err := codegen.Render(src)
	if err != nil {
		log.Fatalf("%s: %v", *in, err)
	}
	if err := os.WriteFile(*out, code, 0o644); err != nil {
		log.Fatal(err)
	}
}
