package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/fewerparts/distroless/internal/rootfs"
)

func main() {
	var req rootfs.Request
	err := json.NewDecoder(os.Stdin).Decode(&req)
	if err == nil {
		var archive []rootfs.Archive
		archive, err = rootfs.Assemble(req)
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(archive)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
