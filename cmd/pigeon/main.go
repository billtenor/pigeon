// Command pigeon runs commands on a faster machine over ssh, as a prefix.
package main

import (
	"os"

	"github.com/billtenor/pigeon/internal/app"
)

func main() {
	os.Exit(app.Main(os.Args[1:]))
}
