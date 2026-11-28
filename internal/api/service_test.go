// SPDX-License-Identifier: GPL-2.0-or-later

package api

import (
	"encoding/xml"
	"reflect"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestVanished(t *testing.T) {
	t.Parallel()

	good := func() *dbus.Signal {
		return &dbus.Signal{
			Sender: "org.freedesktop.DBus", Path: "/org/freedesktop/DBus",
			Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []any{":1.42", ":1.42", ""},
		}
	}

	tests := []struct {
		name   string
		edit   func(*dbus.Signal)
		want   string
		wantOK bool
	}{
		{name: "name vanished", edit: func(*dbus.Signal) {}, want: ":1.42", wantOK: true},
		{name: "forged by another client", edit: func(s *dbus.Signal) { s.Sender = ":1.66" }},
		{name: "wrong path", edit: func(s *dbus.Signal) { s.Path = "/org/example/Fake" }},
		{name: "other signal", edit: func(s *dbus.Signal) { s.Name = "org.freedesktop.DBus.NameAcquired" }},
		{name: "new owner", edit: func(s *dbus.Signal) { s.Body = []any{"org.example.Name", "", ":1.43"} }},
		{name: "bad body", edit: func(s *dbus.Signal) { s.Body = []any{uint32(7)} }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sig := good()
			tc.edit(sig)

			got, ok := vanished(sig)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("vanished = %q, %v; want %q, %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestProperties(t *testing.T) {
	t.Parallel()

	p := properties{s: &Service{snapshot: `{"schema":1,"seq":7}`}}
	value := dbus.MakeVariant(`{"schema":1,"seq":7}`)

	tests := []struct {
		name     string
		call     func() (any, *dbus.Error)
		want     any
		wantName string
	}{
		{
			name: "get snapshot",
			call: func() (any, *dbus.Error) { return p.Get(Interface, "Snapshot") },
			want: value,
		},
		{
			name: "get all",
			call: func() (any, *dbus.Error) { return p.GetAll(Interface) },
			want: map[string]dbus.Variant{"Snapshot": value},
		},
		{
			name:     "get unknown property",
			call:     func() (any, *dbus.Error) { return p.Get(Interface, "Devices") },
			want:     dbus.Variant{},
			wantName: "org.freedesktop.DBus.Error.UnknownProperty",
		},
		{
			name:     "get unknown interface",
			call:     func() (any, *dbus.Error) { return p.Get("org.example.Other", "Snapshot") },
			want:     dbus.Variant{},
			wantName: "org.freedesktop.DBus.Error.UnknownInterface",
		},
		{
			name:     "get all unknown interface",
			call:     func() (any, *dbus.Error) { return p.GetAll("org.example.Other") },
			want:     map[string]dbus.Variant(nil),
			wantName: "org.freedesktop.DBus.Error.UnknownInterface",
		},
		{
			name:     "set is refused",
			call:     func() (any, *dbus.Error) { return nil, p.Set(Interface, "Snapshot", dbus.MakeVariant("{}")) },
			wantName: "org.freedesktop.DBus.Error.PropertyReadOnly",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := tc.call()

			name := ""
			if err != nil {
				name = err.Name
			}

			if name != tc.wantName || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, error %q; want %#v, error %q", got, name, tc.want, tc.wantName)
			}
		})
	}
}

// TestIntrospection pins the introspection data to the widget's calls
// (widget/contents/code/names.js SIGNATURES) and design section 8.
func TestIntrospection(t *testing.T) {
	t.Parallel()

	type arg struct {
		Type      string `xml:"type,attr"`
		Direction string `xml:"direction,attr"`
	}

	type member struct {
		Name   string `xml:"name,attr"`
		Args   []arg  `xml:"arg"`
		Type   string `xml:"type,attr"`
		Access string `xml:"access,attr"`
	}

	var node struct {
		Interfaces []struct {
			Name       string   `xml:"name,attr"`
			Methods    []member `xml:"method"`
			Signals    []member `xml:"signal"`
			Properties []member `xml:"property"`
		} `xml:"interface"`
	}

	if err := xml.Unmarshal([]byte(introspection), &node); err != nil {
		t.Fatalf("introspection is not XML: %v", err)
	}

	sig := func(m member, dir string) string {
		var b strings.Builder

		for _, a := range m.Args {
			if a.Direction == dir || (dir == "in" && a.Direction == "") {
				b.WriteString(a.Type)
			}
		}

		return b.String()
	}

	got := map[string]string{}

	for _, in := range node.Interfaces {
		if in.Name != Interface {
			got["interface "+in.Name] = ""

			continue
		}

		for _, m := range in.Methods {
			got["method "+m.Name] = sig(m, "in") + "→" + sig(m, "out")
		}

		for _, s := range in.Signals {
			got["signal "+s.Name] = sig(s, "in")
		}

		for _, p := range in.Properties {
			got["property "+p.Name] = p.Type + " " + p.Access
		}
	}

	want := map[string]string{
		"interface org.freedesktop.DBus.Introspectable": "",
		"interface org.freedesktop.DBus.Properties":     "",
		"method Attach":             "→",
		"method Detach":             "→",
		"method AllowMode":          "u→u",
		"method AllowOnce":          "u→u",
		"method AllowDevice":        "u→u",
		"method Dismiss":            "u→u",
		"method BlockNow":           "u→u",
		"method BlockMode":          "u→u",
		"method BlockDevice":        "u→u",
		"method RemoveRule":         "u→u",
		"method ForgetDevice":       "s→u",
		"method ForgetMode":         "ss→u",
		"method SetModeRule":        "ss→u",
		"method Undo":               "u→u",
		"method StartUsbGuard":      "→u",
		"method Refresh":            "→",
		"method SetPreferences":     "a{sv}→",
		"method Show":               "→",
		"signal AttentionRequested": "s",
		"signal CommandFinished":    "ubs",
		"signal ShowRequested":      "",
		"property Snapshot":         "s read",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("introspection members:\n got %v\nwant %v", got, want)
	}
}
