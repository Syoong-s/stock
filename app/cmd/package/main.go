// Command package builds complete Windows releases using Go cross-compilation.
// Run from the app directory after building the frontend.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/json"
	"flag"
	"fmt"
	"image/png"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

type target struct {
	arch, display string
	coff          winres.Arch
	machine       uint16
}

var targets = []target{{"amd64", "x64", winres.ArchAMD64, pe.IMAGE_FILE_MACHINE_AMD64}, {"arm64", "arm64", winres.ArchARM64, pe.IMAGE_FILE_MACHINE_ARM64}}

// check stops immediately on any missing release component.
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// read loads a required release input.
func read(path string) []byte { b, err := os.ReadFile(path); check(err); return b }

// versionNumbers accepts release tags vMAJOR.MINOR.PATCH without build flags.
func versionNumbers(tag string) (n [4]uint16) {
	parts := strings.Split(strings.TrimPrefix(tag, "v"), ".")
	if !strings.HasPrefix(tag, "v") || len(parts) != 3 {
		log.Fatal("expected vMAJOR.MINOR.PATCH")
	}
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 10, 16)
		if err != nil || strconv.Itoa(int(v)) != p {
			log.Fatal("invalid version")
		}
		n[i] = uint16(v)
	}
	return
}

// resources assembles a multi-resolution icon, version block and DPI manifest.
func resources(t target, tag string) string {
	var rs winres.ResourceSet
	img, err := png.Decode(bytes.NewReader(read("frontend/dist/icon.png")))
	check(err)
	icon, err := winres.NewIconFromResizedImage(img, []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256})
	check(err)
	check(rs.SetIcon(winres.ID(1), icon))
	v := versionNumbers(tag)
	vi := version.Info{FileVersion: v, ProductVersion: v}
	for key, value := range map[string]string{
		version.ProductName: "观微 Guanwei", version.CompanyName: "Guanwei contributors",
		version.OriginalFilename: "Guanwei.exe", version.FileDescription: "观微 · A 股研究桌面客户端",
		version.FileVersion: tag, version.ProductVersion: tag, version.InternalName: "Guanwei",
	} {
		check(vi.Set(0x0804, key, value))
	}
	rs.SetVersionInfo(vi)
	rs.SetManifest(winres.AppManifest{Description: "Guanwei", Compatibility: winres.Win10AndAbove,
		DPIAwareness: winres.DPIPerMonitorV2, ExecutionLevel: winres.AsInvoker, LongPathAware: true, UseCommonControlsV6: true})
	path := "rsrc_windows_" + t.arch + ".syso"
	f, err := os.Create(path)
	check(err)
	check(rs.WriteObject(f, t.coff))
	check(f.Close())
	return path
}

// windowsGo always disables cgo and uses the Windows build graph.
func windowsGo(arch string, args ...string) *exec.Cmd {
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH="+arch, "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	return cmd
}

// license adds the shipped dependency's actual license verbatim.
func license(buf *bytes.Buffer, id, dir string) {
	for _, name := range []string{"LICENSE", "LICENSE.txt", "LICENSE.md", "COPYING"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			fmt.Fprintf(buf, "\n\n===== %s =====\n\n", id)
			buf.Write(data)
			return
		}
	}
	log.Fatalf("missing license for %s", id)
}

// notices follows the actual production module graph and npm lock file.
func notices(arch string) []byte {
	var buf bytes.Buffer
	buf.WriteString("Guanwei — Third-party software notices\n")
	license(&buf, "Go "+runtime.Version(), runtime.GOROOT())
	data, err := windowsGo(arch, "list", "-deps", "-tags", "desktop,production", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}|{{.Dir}}{{end}}{{end}}", ".").Output()
	check(err)
	modules := map[string]string{}
	for line := range strings.Lines(string(data)) {
		if id, dir, ok := strings.Cut(strings.TrimSpace(line), "|"); ok {
			modules[id] = dir
		}
	}
	var lock struct {
		Packages map[string]struct {
			Version  string
			Dev      bool
			Optional bool
		}
	}
	check(json.Unmarshal(read("frontend/package-lock.json"), &lock))
	for path, p := range lock.Packages {
		if path == "" || p.Dev || p.Optional {
			continue
		}
		modules[strings.TrimPrefix(path, "node_modules/")+"@"+p.Version] = filepath.Join("frontend", path)
	}
	var names []string
	for id := range modules {
		names = append(names, id)
	}
	slices.Sort(names)
	for _, id := range names {
		license(&buf, id, modules[id])
	}
	return buf.Bytes()
}

// bundle writes a deterministic, flat archive and verifies its CRCs by
// reopening every entry before publishing a checksum.
func bundle(path, folder string, names []string) string {
	f, err := os.Create(path)
	check(err)
	w := zip.NewWriter(f)
	for _, name := range names {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		entry, err := w.CreateHeader(h)
		check(err)
		_, err = entry.Write(read(filepath.Join(folder, name)))
		check(err)
	}
	check(w.Close())
	check(f.Close())
	z, err := zip.OpenReader(path)
	check(err)
	if len(z.File) != len(names) {
		log.Fatal("incomplete archive")
	}
	for _, file := range z.File {
		in, err := file.Open()
		check(err)
		_, err = io.Copy(io.Discard, in)
		check(err)
		check(in.Close())
	}
	check(z.Close())
	return fmt.Sprintf("%x  %s\n", sha256.Sum256(read(path)), filepath.Base(path))
}

// build verifies PE architecture, Windows GUI subsystem and resource section.
func build(t target, tag, dir string) string {
	base := "Guanwei-" + tag + "-windows-" + t.display
	folder := filepath.Join(dir, base)
	check(os.MkdirAll(folder, 0755))
	exe := filepath.Join(folder, "Guanwei.exe")
	rsrc := resources(t, tag)
	cmd := windowsGo(t.arch, "build", "-tags", "desktop,production", "-trimpath", "-buildvcs=false", "-ldflags",
		"-s -w -H windowsgui -X github.com/Syoong-s/stock/app/internal/desk.Version="+tag, "-o", exe, ".")
	err := cmd.Run()
	check(os.Remove(rsrc))
	check(err)
	p, err := pe.Open(exe)
	check(err)
	h, ok := p.OptionalHeader.(*pe.OptionalHeader64)
	if p.Machine != t.machine || !ok || h.Subsystem != 2 || p.Section(".rsrc") == nil {
		log.Fatal("invalid Windows binary")
	}
	check(p.Close())
	check(os.WriteFile(filepath.Join(folder, "LICENSE.txt"), read("../LICENSE"), 0644))
	check(os.WriteFile(filepath.Join(folder, "快速入门.txt"), read("../docs/快速入门.txt"), 0644))
	check(os.WriteFile(filepath.Join(folder, "THIRD-PARTY-NOTICES.txt"), notices(t.arch), 0644))
	return bundle(folder+".zip", folder, []string{"Guanwei.exe", "快速入门.txt", "LICENSE.txt", "THIRD-PARTY-NOTICES.txt"})
}

// main emits x64 and ARM64 archives with one shared checksum manifest.
func main() {
	tag := flag.String("version", "v0.1.0", "release version")
	dir := flag.String("out", "../release", "output directory")
	flag.Parse()
	versionNumbers(*tag)
	var hashes string
	for _, t := range targets {
		fmt.Println("Building", *tag, t.display)
		hashes += build(t, *tag, *dir)
	}
	check(os.WriteFile(filepath.Join(*dir, "SHA256SUMS.txt"), []byte(hashes), 0644))
	fmt.Print(hashes)
}
