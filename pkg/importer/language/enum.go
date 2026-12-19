package language

import (
	"fmt"
	"strings"
)

func renderImportedEnum(out *strings.Builder, name string, cases []string) {
	fmt.Fprintf(out, "\nENUM %s:\n", name)
	for _, name := range cases {
		fmt.Fprintf(out, "    CASE %s\n", name)
	}
}
