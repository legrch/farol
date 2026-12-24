package main

import (
	"github.com/legrch/farol/apps/engine/boot"
	"os"
)

func main() { os.Exit(boot.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
