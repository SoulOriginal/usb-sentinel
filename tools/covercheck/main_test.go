// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

const mainSrc = `package main

func helper() {
	x := 1
	_ = x
}

func main() {
	helper()
}
`

func fsWith(profile string) fs.FS {
	return fstest.MapFS{
		"cover.out":                {Data: []byte(profile)},
		"cmd/usb-sentinel/main.go": {Data: []byte(mainSrc)},
		"tools/covercheck/main.go": {Data: []byte(mainSrc)},
	}
}

func runWith(t *testing.T, fsys fs.FS, args ...string) (int, string, string) {
	t.Helper()

	var out, errb bytes.Buffer

	code := run(args, fsys, &out, &errb)

	return code, out.String(), errb.String()
}

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		profile  string
		wantCode int
		wantOut  string
		wantErr  []string
	}{
		{
			name: "all covered",
			profile: "mode: atomic\n" +
				"usbsentinel/internal/rule/parse.go:10.2,12.3 2 5\n" +
				"usbsentinel/internal/rule/parse.go:14.2,15.3 0 0\n",
			wantOut: "covercheck: ok, 2 statements, all covered",
		},
		{
			name: "uncovered statement is reported with file and line",
			profile: "mode: atomic\n" +
				"usbsentinel/internal/rule/zeta.go:30.2,31.3 1 0\n" +
				"usbsentinel/internal/rule/parse.go:20.2,22.3 3 0\n" +
				"usbsentinel/internal/rule/parse.go:10.2,12.3 2 1\n" +
				"usbsentinel/internal/rule/parse.go:5.2,6.3 1 0\n",
			wantCode: 1,
			wantErr: []string{
				"internal/rule/parse.go:5: 1 uncovered statement(s)",
				"internal/rule/parse.go:20: 3 uncovered statement(s)",
				"internal/rule/zeta.go:30: 1 uncovered statement(s)",
				"FAIL, 5 of 7 statements uncovered",
			},
		},
		{
			name: "a block run by any test binary is covered",
			profile: "mode: atomic\n" +
				"usbsentinel/internal/rule/parse.go:10.2,12.3 2 0\n" +
				"usbsentinel/internal/rule/parse.go:10.2,12.3 2 3\n" +
				"usbsentinel/internal/rule/parse.go:20.2,22.3 1 0\n" +
				"usbsentinel/internal/rule/parse.go:20.2,22.3 1 0\n",
			wantCode: 1,
			wantErr:  []string{"internal/rule/parse.go:20: 1 uncovered statement(s)", "FAIL, 1 of 3 statements uncovered"},
		},
		{
			name: "func main of the daemon is excluded",
			profile: "mode: atomic\n" +
				"usbsentinel/cmd/usb-sentinel/main.go:9.13,10.2 1 0\n" +
				"usbsentinel/cmd/usb-sentinel/main.go:4.2,5.3 1 1\n",
			wantOut: "covercheck: ok, 1 statements, all covered",
		},
		{
			name: "other code in main.go is gated",
			profile: "mode: atomic\n" +
				"usbsentinel/cmd/usb-sentinel/main.go:4.2,5.3 1 0\n",
			wantCode: 1,
			wantErr:  []string{"cmd/usb-sentinel/main.go:4: 1 uncovered statement(s)"},
		},
		{
			name: "block starting before main is gated",
			profile: "mode: atomic\n" +
				"usbsentinel/cmd/usb-sentinel/main.go:7.1,10.2 1 0\n",
			wantCode: 1,
			wantErr:  []string{"cmd/usb-sentinel/main.go:7: 1 uncovered statement(s)"},
		},
		{
			name: "covercheck main is excluded too",
			profile: "mode: atomic\n" +
				"usbsentinel/tools/covercheck/main.go:9.2,9.10 1 0\n",
			wantOut: "covercheck: ok, 0 statements, all covered",
		},
		{
			name: "testbus is not gated",
			profile: "mode: atomic\n" +
				"usbsentinel/internal/testbus/bus.go:9.2,9.10 4 0\n" +
				"usbsentinel/internal/rule/parse.go:1.1,2.2 1 1\n",
			wantOut: "covercheck: ok, 1 statements, all covered",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			code, out, errOut := runWith(t, fsWith(tt.profile), "cover.out")
			if code != tt.wantCode {
				t.Fatalf("exit = %d, want %d\nstdout: %s\nstderr: %s", code, tt.wantCode, out, errOut)
			}

			if !strings.Contains(out, tt.wantOut) {
				t.Fatalf("stdout = %q, want it to contain %q", out, tt.wantOut)
			}

			last := -1

			for _, w := range tt.wantErr {
				i := strings.Index(errOut, w)
				if i < 0 || i < last {
					t.Fatalf("stderr = %q, want %q in order", errOut, w)
				}

				last = i
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		fsys    fs.FS
		args    []string
		wantErr string
	}{
		{"no args", fsWith(""), nil, "usage:"},
		{"two args", fsWith(""), []string{"a", "b"}, "usage:"},
		{"missing profile", fsWith(""), []string{"nope.out"}, "nope.out"},
		{"empty profile", fsWith(""), []string{"cover.out"}, "missing mode line"},
		{"no mode line", fsWith("usbsentinel/a.go:1.1,2.2 1 1\n"), []string{"cover.out"}, "missing mode line"},
		{"line without colon", fsWith("mode: set\nnonsense\n"), []string{"cover.out"}, "no file name"},
		{"bad numbers", fsWith("mode: set\nusbsentinel/a.go:x.y\n"), []string{"cover.out"}, "profile line 2"},
		{
			"main.go unreadable",
			fstest.MapFS{"cover.out": {Data: []byte("mode: set\nusbsentinel/cmd/usb-sentinel/main.go:1.1,2.2 1 1\n")}},
			[]string{"cover.out"},
			"main.go",
		},
		{
			"main.go unparsable",
			fstest.MapFS{
				"cover.out":                {Data: []byte("mode: set\nusbsentinel/cmd/usb-sentinel/main.go:1.1,2.2 1 1\n")},
				"cmd/usb-sentinel/main.go": {Data: []byte("package")},
			},
			[]string{"cover.out"},
			"main.go",
		},
		{
			"main.go without func main",
			fstest.MapFS{
				"cover.out":                {Data: []byte("mode: set\nusbsentinel/cmd/usb-sentinel/main.go:1.1,2.2 1 1\n")},
				"cmd/usb-sentinel/main.go": {Data: []byte("package main\n\nvar x = 1\n\nfunc (t T) main() {}\n\ntype T int\n")},
			},
			[]string{"cover.out"},
			"no func main",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			code, _, errOut := runWith(t, tt.fsys, tt.args...)
			if code != 2 || !strings.Contains(errOut, tt.wantErr) {
				t.Fatalf("exit = %d, stderr = %q, want 2 and %q", code, errOut, tt.wantErr)
			}
		})
	}
}
