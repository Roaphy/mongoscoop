// Copyright 2026 Ahmed Habeeb
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Builds the mongoscoop .deb without dpkg-deb: it stages the same files as
// packaging/build-deb.sh, then writes control.tar.gz, data.tar.gz and the ar
// wrapper itself. Used once on a Windows machine to make a package to test.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type entry struct {
	name  string // "./control"
	path  string
	mode  int64
	dir   bool
	mtime time.Time
}

func main() {
	if len(os.Args) != 6 {
		fmt.Fprintln(os.Stderr, "usage: deb <root> <binary> <out.deb> <version> <arch>")
		os.Exit(2)
	}
	root, binary, out, version, arch := os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5]
	stage := filepath.Join(root, "debroot", "mongoscoop_"+version+"_"+arch)
	if err := os.RemoveAll(stage); err != nil {
		fail(err)
	}

	now := time.Now()
	dirs := []string{
		"DEBIAN", "usr/bin", "lib/systemd/system",
		"usr/share/applications", "usr/share/icons/hicolor/scalable/apps",
		"usr/share/doc/mongoscoop",
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(stage, dir), 0o755); err != nil {
			fail(err)
		}
	}

	copyFile := func(from, to string, mode int64) {
		data, err := os.ReadFile(from)
		if err != nil {
			fail(err)
		}
		// A Windows checkout has CRLF line endings. A script with CRLF has a
		// broken #! line, and dpkg then says "No such file or directory", so
		// every text file is written with LF. The binary is left alone.
		if to != "usr/bin/mongoscoop" {
			data = []byte(strings.ReplaceAll(string(data), "\r\n", "\n"))
		}
		if err := os.WriteFile(filepath.Join(stage, to), data, os.FileMode(mode)); err != nil {
			fail(err)
		}
	}

	copyFile(binary, "usr/bin/mongoscoop", 0o755)
	copyFile(filepath.Join(root, "packaging/mongoscoop.service"), "lib/systemd/system/mongoscoop.service", 0o644)
	copyFile(filepath.Join(root, "packaging/mongoscoop.desktop"), "usr/share/applications/mongoscoop.desktop", 0o644)
	copyFile(filepath.Join(root, "packaging/mongoscoop.svg"), "usr/share/icons/hicolor/scalable/apps/mongoscoop.svg", 0o644)
	copyFile(filepath.Join(root, "packaging/debian/copyright"), "usr/share/doc/mongoscoop/copyright", 0o644)
	copyFile(filepath.Join(root, "README.md"), "usr/share/doc/mongoscoop/README.md", 0o644)
	copyFile(filepath.Join(root, "LICENSE"), "usr/share/doc/mongoscoop/LICENSE", 0o644)

	// The changelog and the control file take the version from the spec, so one
	// bump is enough.
	changelog, err := os.ReadFile(filepath.Join(root, "packaging/debian/changelog"))
	if err != nil {
		fail(err)
	}
	var packed bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	text := strings.ReplaceAll(string(changelog), "\r\n", "\n")
	if _, err := gz.Write([]byte(strings.ReplaceAll(text, "@VERSION@", version))); err != nil {
		fail(err)
	}
	if err := gz.Close(); err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "usr/share/doc/mongoscoop/changelog.Debian.gz"), packed.Bytes(), 0o644); err != nil {
		fail(err)
	}

	installed := installedSize(stage)
	control, err := os.ReadFile(filepath.Join(root, "packaging/debian/control"))
	if err != nil {
		fail(err)
	}
	controlText := strings.ReplaceAll(string(control), "\r\n", "\n")
	controlText = strings.ReplaceAll(controlText, "@VERSION@", version)
	controlText = strings.ReplaceAll(controlText, "@ARCH@", arch)
	controlText = strings.ReplaceAll(controlText, "@INSTALLED_SIZE@", strconv.FormatInt(installed, 10))
	if err := os.WriteFile(filepath.Join(stage, "DEBIAN/control"), []byte(controlText), 0o644); err != nil {
		fail(err)
	}
	for _, script := range []string{"postinst", "prerm", "postrm"} {
		copyFile(filepath.Join(root, "packaging/debian", script), "DEBIAN/"+script, 0o755)
	}

	controlTar, err := tarball(stage, true, now)
	if err != nil {
		fail(err)
	}
	dataTar, err := tarball(stage, false, now)
	if err != nil {
		fail(err)
	}

	if err := writeAr(out, controlTar, dataTar, now); err != nil {
		fail(err)
	}
	info, err := os.Stat(out)
	if err != nil {
		fail(err)
	}
	fmt.Printf("built %s (%d bytes, installed %d KiB)\n", out, info.Size(), installed)
}

// installedSize counts KiB the way du -sk does: every directory takes a block
// and every file is rounded up to one.
func installedSize(stage string) int64 {
	var total int64
	_ = filepath.Walk(stage, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		if info.IsDir() {
			total += 4
			return nil
		}
		total += (info.Size() + 1023) / 1024
		return nil
	})
	return total
}

// tarball writes one of the two member archives. control is true for
// control.tar.gz, which holds DEBIAN only; false for data.tar.gz, which holds
// everything else.
func tarball(stage string, control bool, now time.Time) ([]byte, error) {
	// The modes are set here, not read from the disk: on Windows a file has no
	// useful permission bits, and dpkg wants 0755 for a program and 0644 for
	// the rest.
	modes := map[string]int64{
		"usr/bin/mongoscoop": 0o755,
		// The control archive is written without the DEBIAN prefix.
		"postinst": 0o755,
		"prerm":    0o755,
		"postrm":   0o755,
	}

	var entries []entry
	err := filepath.Walk(stage, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(stage, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		top := strings.SplitN(rel, "/", 2)[0]
		if control {
			// Only the DEBIAN directory, and no root entry: that is what
			// dpkg-deb puts in control.tar.gz.
			if rel == "." {
				return nil
			}
			if top != "DEBIAN" {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			// dpkg wants ./control, not ./DEBIAN/control.
			rel = strings.TrimPrefix(rel, "DEBIAN")
			rel = strings.TrimPrefix(rel, "/")
			if rel == "" {
				return nil
			}
		} else if top == "DEBIAN" {
			return filepath.SkipDir
		}
		if rel == "." {
			rel = ""
		}
		mode := int64(0o644)
		if info.IsDir() {
			mode = 0o755
		} else if set, ok := modes[rel]; ok {
			mode = set
		}
		entries = append(entries, entry{
			name:  "./" + rel,
			path:  path,
			mode:  mode,
			dir:   info.IsDir(),
			mtime: now,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool {
		// A directory comes before what it holds.
		return entries[i].name < entries[j].name
	})

	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		name := e.name
		if e.dir && name != "./" {
			name += "/"
		}
		header := &tar.Header{
			Name:    name,
			Mode:    e.mode,
			Uid:     0,
			Gid:     0,
			Uname:   "root",
			Gname:   "root",
			ModTime: e.mtime,
			Format:  tar.FormatGNU,
		}
		if e.dir {
			header.Typeflag = tar.TypeDir
		} else {
			header.Typeflag = tar.TypeReg
			info, err := os.Stat(e.path)
			if err != nil {
				return nil, err
			}
			header.Size = info.Size()
		}
		if err := tw.WriteHeader(header); err != nil {
			return nil, err
		}
		if !e.dir {
			data, err := os.ReadFile(e.path)
			if err != nil {
				return nil, err
			}
			if _, err := tw.Write(data); err != nil {
				return nil, err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeAr writes the .deb: the three members, in the order dpkg-deb uses.
func writeAr(out string, controlTar, dataTar []byte, now time.Time) error {
	members := []struct {
		name string
		data []byte
	}{
		{"debian-binary", []byte("2.0\n")},
		{"control.tar.gz", controlTar},
		{"data.tar.gz", dataTar},
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	file, err := os.Create(out)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := io.WriteString(file, "!<arch>\n"); err != nil {
		return err
	}
	for _, member := range members {
		header := fmt.Sprintf("%-16s%-12d%-6d%-6d%-8s%-10d`\n",
			member.name, now.Unix(), 0, 0, "100644", len(member.data))
		if len(header) != 60 {
			return fmt.Errorf("bad ar header for %s: %q", member.name, header)
		}
		if _, err := io.WriteString(file, header); err != nil {
			return err
		}
		if _, err := file.Write(member.data); err != nil {
			return err
		}
		if len(member.data)%2 == 1 {
			if _, err := file.Write([]byte("\n")); err != nil {
				return err
			}
		}
	}
	return nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
