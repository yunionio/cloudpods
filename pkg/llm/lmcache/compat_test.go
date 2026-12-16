package lmcache

import "testing"

func TestParseProbeVersion(t *testing.T) {
	cases := []struct {
		in   string
		want string
		err  bool
	}{
		{in: "0.5.1\n", want: "0.5.1"},
		{in: "lmcache 0.5.2", want: "0.5.2"},
		{in: "v0.4.7", want: "0.4.7"},
		{in: "not a version", err: true},
		{in: "", err: true},
	}
	for _, tc := range cases {
		got, err := ParseProbeVersion(tc.in)
		if tc.err {
			if err == nil {
				t.Fatalf("ParseProbeVersion(%q) expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseProbeVersion(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseProbeVersion(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestCompatible(t *testing.T) {
	cases := []struct {
		name    string
		engine  string
		lmcache string
		wantErr bool
	}{
		{name: "accept empty engine version", engine: "", lmcache: "0.5.5", wantErr: false},
		{name: "accept unparseable engine version", engine: "nightly", lmcache: "0.5.5", wantErr: false},
		{name: "reject empty engine with old cache", engine: "", lmcache: "0.5.4", wantErr: true},
		{name: "reject below 0.20", engine: "0.19.0", lmcache: "0.5.5", wantErr: true},
		{name: "reject 0.20 with 0.5.0", engine: "0.20.1", lmcache: "0.5.0", wantErr: true},
		{name: "reject cache below 0.5.5", engine: "0.20.1", lmcache: "0.5.4", wantErr: true},
		{name: "accept 0.20 with 0.5.5", engine: "0.20.1", lmcache: "0.5.5", wantErr: false},
		{name: "accept 0.22 with 0.5.5", engine: "0.22.0", lmcache: "0.5.5", wantErr: false},
		{name: "reject 0.23 with 0.4.6", engine: "0.23.0", lmcache: "0.4.6", wantErr: true},
		{name: "reject 0.23 with 0.4.7", engine: "0.23.0", lmcache: "0.4.7", wantErr: true},
		{name: "accept 0.23 with 0.5.5", engine: "0.23.0", lmcache: "0.5.5", wantErr: false},
		{name: "accept 0.27 with 0.5.5", engine: "v0.27.1", lmcache: "0.5.5", wantErr: false},
		{name: "reject empty lmcache", engine: "0.20.0", lmcache: "", wantErr: true},
		{name: "strip rc suffix", engine: "0.20.0rc1", lmcache: "0.5.5+cu124", wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Compatible(tc.engine, tc.lmcache)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
