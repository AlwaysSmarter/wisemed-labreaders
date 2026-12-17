package siui

import "testing"

func TestSingleCertificateSession(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sessions []uint32
		want     uint32
		fail     bool
	}{
		{"no user at service startup", nil, 0, true},
		{"console", []uint32{1}, 1, false},
		{"single RDP session", []uint32{7}, 7, false},
		{"ambiguous console and RDP", []uint32{1, 7}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := singleCertificateSession(tc.sessions)
			if got != tc.want || (err != nil) != tc.fail {
				t.Fatalf("got %d, %v", got, err)
			}
		})
	}
}
