// Command write saves the made-up test incident to a folder, for checks that need real files.
package main

import (
	"fmt"
	"os"

	"github.com/HXRIkumar/rootline/internal/evidence/evidencetest"
)

func main() {
	if err := evidencetest.Write(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
