package minio

import (
	"net/url"
	"testing"
)

func TestToProxyPath(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "simple key",
			in:   "http://minio:9000/prime/a.pdf?X-Amz-Signature=abc&X-Amz-Expires=3600",
			want: "/files/prime/a.pdf?X-Amz-Signature=abc&X-Amz-Expires=3600",
		},
		{
			name: "cyrillic key with space keeps percent-encoding",
			in:   "http://minio:9000/prime/%D0%BF%D1%80%D0%B8%D0%BA%D0%B0%D0%B7%201.pdf?X-Amz-Signature=abc",
			want: "/files/prime/%D0%BF%D1%80%D0%B8%D0%BA%D0%B0%D0%B7%201.pdf?X-Amz-Signature=abc",
		},
		{
			name: "nested key keeps slashes",
			in:   "http://minio:9000/prime/2026/07/x.xlsx?X-Amz-Signature=abc",
			want: "/files/prime/2026/07/x.xlsx?X-Amz-Signature=abc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.in)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if got := toProxyPath(u).String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
