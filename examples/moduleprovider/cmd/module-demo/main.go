// Command module-demo exercises explicit module registration through Core.Run.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/dmitriy1ebedev/lane/core"
	"github.com/dmitriy1ebedev/lane/examples/moduleprovider"
)

func main() {
	c, err := core.New(core.Version, nil, nil)
	if err == nil {
		err = moduleprovider.Register(c.Modules())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(c.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
