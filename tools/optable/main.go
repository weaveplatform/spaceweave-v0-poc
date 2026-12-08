// Command optable writes the operation tables from the bundled contracts.
package main

import (
	"fmt"
	"os"

	"github.com/weaveplatform/spaceweave/internal/devtools/optable"
)

func main() {
	if err := optable.Generate("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
