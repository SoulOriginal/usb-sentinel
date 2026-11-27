// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"slices"
	"testing"
)

func TestDataDirs(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"both set", map[string]string{"XDG_DATA_HOME": "/h/data", "XDG_DATA_DIRS": "/a:/b", "HOME": "/h"}, []string{"/h/data", "/a", "/b"}},
		{"defaults", map[string]string{"HOME": "/h"}, []string{"/h/.local/share", "/usr/local/share", "/usr/share"}},
		{"relative entries ignored", map[string]string{"XDG_DATA_HOME": "data", "XDG_DATA_DIRS": "rel:/b:", "HOME": "/h"}, []string{"/h/.local/share", "/b"}},
		{"only relative dirs", map[string]string{"XDG_DATA_DIRS": "rel", "HOME": "/h"}, []string{"/h/.local/share", "/usr/local/share", "/usr/share"}},
		{"no home", map[string]string{"XDG_DATA_DIRS": "/a"}, []string{"/a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := dataDirs(func(k string) string { return tt.env[k] }); !slices.Equal(got, tt.want) {
				t.Errorf("dataDirs = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestImplicitName(t *testing.T) {
	t.Parallel()

	for v, want := range map[uint32]string{
		0: "no", 1: "auth_self", 2: "auth_admin", 3: "auth_self_keep", 4: "auth_admin_keep", 5: "yes", 9: "9",
	} {
		if got := implicitName(v); got != want {
			t.Errorf("implicitName(%d) = %q, want %q", v, got, want)
		}
	}
}
