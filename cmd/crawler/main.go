// Command crawler visits every page on the start URL's subdomain and prints the links
// found on each.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/razvanmuscalu/simple-web-crawler/internal/app"
)

func main() {
	err := app.Run(context.Background(), os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
