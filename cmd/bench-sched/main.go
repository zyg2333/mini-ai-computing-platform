package main

import (
	"fmt"
	"os"

	"github.com/zyg2333/mini-ai-computing-platform/internal/bench"
)

func main() {
	report, err := bench.Report()
	if err == nil {
		_, err = os.Stdout.WriteString(report)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
