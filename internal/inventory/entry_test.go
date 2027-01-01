package inventory

import (
	"maps"
	"testing"
)

func TestLinkResolution(t *testing.T) {
	valid := map[string]Entry{
		"/etc":           {Type: "directory"},
		"/usr":           {Type: "directory"},
		"/usr/tz":        {Type: "file", Mode: 0o644},
		"/etc/localtime": {Type: "symlink", Target: "../usr/tz"},
		"/usr/localtime": {Type: "symlink", Target: "/etc/localtime"},
		"/etc/utc":       {Type: "hardlink", Target: "/usr/tz", Mode: 0o644},
	}
	if err := CheckLinks(valid); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]Entry{
		"escape":                 {Type: "symlink", Target: "../../usr/tz"},
		"dangling":               {Type: "symlink", Target: "/usr/absent"},
		"loop":                   {Type: "symlink", Target: "/usr/localtime"},
		"hard link to directory": {Type: "hardlink", Target: "/usr"},
		"hard link to symlink":   {Type: "hardlink", Target: "/usr/localtime"},
		"hard link permissions":  {Type: "hardlink", Target: "/usr/tz", Mode: 0o600},
	} {
		entries := maps.Clone(valid)
		entries["/etc/localtime"] = bad
		if err := CheckLinks(entries); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
