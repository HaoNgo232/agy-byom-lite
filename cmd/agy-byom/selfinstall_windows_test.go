//go:build windows

package main

import "testing"

func TestIsSameWindowsPath(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		want bool
	}{
		{
			name: "identical case difference",
			a:    `C:\Users\Alice\AppData\Local\agy-byom\bin\agy-byom-lite.exe`,
			b:    `c:\users\alice\appdata\local\AGY-BYOM\BIN\AGY-BYOM-LITE.EXE`,
			want: true,
		},
		{
			name: "forward and back slashes",
			a:    `C:/Users/Alice/AppData/Local/agy-byom/bin/agy-byom-lite.exe`,
			b:    `C:\Users\Alice\AppData\Local\agy-byom\bin\agy-byom-lite.exe`,
			want: true,
		},
		{
			name: "dot segments normalized",
			a:    `C:\Users\Alice\AppData\Local\agy-byom\bin\..\bin\agy-byom-lite.exe`,
			b:    `C:\Users\Alice\AppData\Local\agy-byom\bin\agy-byom-lite.exe`,
			want: true,
		},
		{
			name: "trailing backslash normalized",
			a:    `C:\Users\Alice\AppData\Local\agy-byom\bin\`,
			b:    `C:\Users\Alice\AppData\Local\agy-byom\bin`,
			want: true,
		},
		{
			name: "different directories",
			a:    `C:\Users\Alice\Downloads\agy-byom-lite.exe`,
			b:    `C:\Users\Alice\AppData\Local\agy-byom\bin\agy-byom-lite.exe`,
			want: false,
		},
		{
			name: "empty path is never equal",
			a:    "",
			b:    "",
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSameWindowsPath(tc.a, tc.b); got != tc.want {
				t.Fatalf("isSameWindowsPath(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}
