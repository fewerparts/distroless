package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandBoundary(t *testing.T) {
	t.Setenv("GITHUB_WORKFLOW_REF", "")
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("GITHUB_TOKEN", "")
	for _, args := range [][]string{nil, {"unknown"}, {"inputs", "extra"}, {"verify", "-ref", "latest"}, {"verify", "-ref", "sha256:bad"}, {"verify", "-image", "../base"}, {"notify"}, {"plan"}, {"propose"}, {"health"}} {
		if err := run(t.Context(), args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestCatalogOutputs(t *testing.T) {
	file := filepath.Join(t.TempDir(), "output")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_OUTPUT", file)
	if output("tasks", "[]\nblocked=false") == nil {
		t.Fatal("accepted injected output")
	}
	if err := output("tasks", "[]"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "tasks=[]\n" {
		t.Fatal(err, string(data))
	}
	t.Setenv("GITHUB_STEP_SUMMARY", file)
	t.Chdir("../..")
	if err := run(t.Context(), []string{"inputs"}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(file)
	if err != nil || strings.Count(string(data), "sha256:") != 4 {
		t.Fatal(err, string(data))
	}
}
