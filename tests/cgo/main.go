package main

import "C"
import (
	"fmt"
	"net"
	"os"
	"os/user"
)

func main() {
	current, err := user.Current()
	if err != nil || current.Username != "nonroot" || current.Uid != "65532" || current.Gid != "65532" {
		fmt.Fprintln(os.Stderr, "cgo user lookup", current, err)
		os.Exit(1)
	}
	ips, err := net.LookupHost("localhost")
	if err != nil || len(ips) == 0 {
		fmt.Fprintln(os.Stderr, "cgo host lookup", ips, err)
		os.Exit(1)
	}
	fmt.Println("ok")
}
