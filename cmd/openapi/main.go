// Command openapi prints the admin API's OpenAPI 3.1 document to stdout. It opens no
// database; the admin's TypeScript types are generated from its output.
package main

import (
	"fmt"
	"os"

	"openholm.com/core/adminapi"
)

func main() {
	spec, err := adminapi.Spec(adminapi.Deps{})
	if err != nil {
		fmt.Fprintln(os.Stderr, "openapi:", err)
		os.Exit(1)
	}
	os.Stdout.Write(append(spec, '\n'))
}
