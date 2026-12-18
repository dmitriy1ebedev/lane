// Command lane is the minimal binary built from the public core. Concrete
// overlays register their own drivers, modules and command handlers before
// calling Core.Run; this binary intentionally registers none.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/dmitriy1ebedev/lane/core"
)

func main() {
	c, err := core.New(core.Version, nil, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "lane:", err)
		os.Exit(1)
	}
	os.Exit(c.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
