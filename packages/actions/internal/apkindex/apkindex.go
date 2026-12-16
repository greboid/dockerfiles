// Package apkindex reads Alpine APKINDEX archives.
package apkindex

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"strings"
)

// Member pulls the APKINDEX member out of an APKINDEX.tar.gz.
func Member(gz []byte) ([]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, fmt.Errorf("gunzip APKINDEX: %w", err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("APKINDEX member not found")
		}
		if err != nil {
			return nil, err
		}
		if hdr.Name == "APKINDEX" && hdr.Typeflag == tar.TypeReg {
			return io.ReadAll(tr)
		}
	}
}

// Versions lists every version of each package in an APKINDEX, in index order.
func Versions(index []byte) map[string][]string {
	out := map[string][]string{}
	var name, version string
	flush := func() {
		if name != "" && version != "" {
			out[name] = append(out[name], version)
		}
		name, version = "", ""
	}
	for line := range strings.SplitSeq(string(index), "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "P:"):
			name = strings.TrimPrefix(line, "P:")
		case strings.HasPrefix(line, "V:"):
			version = strings.TrimPrefix(line, "V:")
		}
	}
	flush()
	return out
}
