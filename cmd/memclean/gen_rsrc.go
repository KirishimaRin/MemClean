//go:build ignore

// gen_rsrc.go generates MemClean's multi-size Windows icon (16..256px),
// PerMonitorV2 DPI manifest, and VERSIONINFO, then compiles them into
// rsrc_windows_amd64.syso using windres so CGO_ENABLED=0 builds embed
// full native Windows resources automatically.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
)

const manifestXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0" xmlns:asmv3="urn:schemas-microsoft-com:asm.v3">
  <assemblyIdentity version="0.1.0.0" processorArchitecture="amd64" name="MemClean" type="win32"/>
  <description>MemClean Memory Utility</description>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
      <supportedOS Id="{1f676c76-80e1-4239-95bb-83d0f6d0da78}"/>
      <supportedOS Id="{4a2f28e3-53b9-4441-ba9c-d69d4a4a6e38}"/>
      <supportedOS Id="{35138b9a-5d96-4fbd-8e2d-a2440225f93a}"/>
    </application>
  </compatibility>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <asmv3:application>
    <asmv3:windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
      <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
    </asmv3:windowsSettings>
  </asmv3:application>
</assembly>
`

const rcScript = `1 ICON "memclean.ico"
1 24 "memclean.manifest"

1 VERSIONINFO
 FILEVERSION 0,1,0,0
 PRODUCTVERSION 0,1,0,0
 FILEFLAGSMASK 0x3fL
 FILEFLAGS 0x0L
 FILEOS 0x40004L
 FILETYPE 0x1L
 FILESUBTYPE 0x0L
BEGIN
    BLOCK "StringFileInfo"
    BEGIN
        BLOCK "040904B0"
        BEGIN
            VALUE "CompanyName", "MemClean\0"
            VALUE "FileDescription", "MemClean Memory Utility\0"
            VALUE "FileVersion", "0.1.0.0\0"
            VALUE "InternalName", "memclean\0"
            VALUE "OriginalFilename", "memclean.exe\0"
            VALUE "ProductName", "MemClean\0"
            VALUE "ProductVersion", "0.1.0.0\0"
        END
    END
    BLOCK "VarFileInfo"
    BEGIN
        VALUE "Translation", 0x0409, 1200
    END
END
`

func main() {
	previewOut := flag.String("preview", "", "optional path to write 256px PNG preview")
	flag.Parse()

	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	pngFrames := make([][]byte, len(sizes))
	for i, sz := range sizes {
		img := renderAppIcon(sz)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			fatalf("encode %dpx PNG: %v", sz, err)
		}
		pngFrames[i] = buf.Bytes()
		if sz == 256 && *previewOut != "" {
			if err := os.WriteFile(*previewOut, buf.Bytes(), 0o644); err != nil {
				fatalf("write preview %s: %v", *previewOut, err)
			}
		}
	}

	icoBytes := encodeICO(sizes, pngFrames)

	tmpDir, err := os.MkdirTemp("", "memclean-rsrc-*")
	if err != nil {
		fatalf("mktemp: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	icoPath := filepath.Join(tmpDir, "memclean.ico")
	manPath := filepath.Join(tmpDir, "memclean.manifest")
	rcPath := filepath.Join(tmpDir, "memclean.rc")
	if err := os.WriteFile(icoPath, icoBytes, 0o644); err != nil {
		fatalf("write ico: %v", err)
	}
	if err := os.WriteFile(manPath, []byte(manifestXML), 0o644); err != nil {
		fatalf("write manifest: %v", err)
	}
	if err := os.WriteFile(rcPath, []byte(rcScript), 0o644); err != nil {
		fatalf("write rc: %v", err)
	}

	outPath := "rsrc_windows_amd64.syso"
	cmd := exec.Command("windres", "-F", "pe-x86-64", "-I", tmpDir, "-i", rcPath, "-o", outPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		fatalf("windres failed: %v\n%s", err, string(out))
	}
	fmt.Printf("Generated %s (%d icon sizes: %v)\n", outPath, len(sizes), sizes)
}

func fatalf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func encodeICO(sizes []int, frames [][]byte) []byte {
	var buf bytes.Buffer
	// ICONDIR header: reserved=0, type=1 (ICO), count=len(sizes)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(sizes)))

	offset := uint32(6 + 16*len(sizes))
	for i, sz := range sizes {
		dim := byte(sz)
		if sz >= 256 {
			dim = 0 // ICO spec: 0 means 256px
		}
		buf.WriteByte(dim)                                           // width
		buf.WriteByte(dim)                                           // height
		buf.WriteByte(0)                                             // color count
		buf.WriteByte(0)                                             // reserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))       // planes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))      // bit count
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(frames[i])))
		_ = binary.Write(&buf, binary.LittleEndian, offset)
		offset += uint32(len(frames[i]))
	}
	for _, f := range frames {
		buf.Write(f)
	}
	return buf.Bytes()
}

// renderAppIcon draws the crisp MemClean cobalt squircle + minimalist memory chip icon
// using analytical signed-distance-field anti-aliasing with 4x4 subpixel supersampling.
func renderAppIcon(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	invSS := 1.0 / float64(ss*ss)

	// Scale pin/stroke thickness slightly bolder at tiny 16–24px sizes for crisp taskbar legibility.
	smallBoost := 1.0
	if size <= 24 {
		smallBoost = 1.18
	}

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var rSum, gSum, bSum, aSum float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					// Normalized coordinates in [-1, 1]
					u := ((float64(px)+(float64(sx)+0.5)/float64(ss))/float64(size))*2.0 - 1.0
					v := ((float64(py)+(float64(sy)+0.5)/float64(ss))/float64(size))*2.0 - 1.0
					r, g, b, a := sampleIconPixel(u, v, smallBoost)
					rSum += r * a
					gSum += g * a
					bSum += b * a
					aSum += a
				}
			}
			a := aSum * invSS
			if a <= 0.0001 {
				continue
			}
			r := clamp01((rSum * invSS) / a)
			g := clamp01((gSum * invSS) / a)
			b := clamp01((bSum * invSS) / a)
			img.SetRGBA(px, py, color.RGBA{
				R: uint8(math.Round(r * 255)),
				G: uint8(math.Round(g * 255)),
				B: uint8(math.Round(b * 255)),
				A: uint8(math.Round(clamp01(a) * 255)),
			})
		}
	}
	return img
}

func sampleIconPixel(u, v, boost float64) (float64, float64, float64, float64) {
	// Outer rounded squircle badge
	bgD := sdRoundRect(u, v, 0.90, 0.90, 0.24)
	if bgD > 0 {
		return 0, 0, 0, 0
	}

	// Cobalt-to-royal-blue vertical gradient with subtle top sheen
	t := clamp01((v + 0.90) / 1.80)
	r := lerp(0.18, 0.09, t)
	g := lerp(0.47, 0.29, t)
	b := lerp(0.96, 0.78, t)

	// Subtle luminous top-left rim highlight
	if bgD > -0.045 {
		rim := clamp01((0.4 - v) * 0.5)
		r = lerp(r, 0.62, rim*0.35)
		g = lerp(g, 0.80, rim*0.35)
		b = lerp(b, 1.00, rim*0.35)
	}

	// Memory chip pins (3 pins on each of the 4 sides, aligned with iconAppChip)
	pinHalfW := 0.048 * boost
	pinLen := 0.145
	pinOffsets := [3]float64{-0.26, 0.0, 0.26}
	onPin := false
	for _, off := range pinOffsets {
		// Top & bottom vertical pins
		if sdRoundRect(u-off, math.Abs(v)-0.52-pinLen*0.5, pinHalfW, pinLen*0.5, pinHalfW*0.6) <= 0 {
			onPin = true
			break
		}
		// Left & right horizontal pins
		if sdRoundRect(math.Abs(u)-0.52-pinLen*0.5, v-off, pinLen*0.5, pinHalfW, pinHalfW*0.6) <= 0 {
			onPin = true
			break
		}
	}
	if onPin {
		return 0.86, 0.93, 1.0, 1.0
	}

	// Outer chip frame (crisp white stroke around rounded square)
	chipOuter := sdRoundRect(u, v, 0.50, 0.50, 0.12)
	chipInner := sdRoundRect(u, v, 0.50-0.095*boost, 0.50-0.095*boost, 0.055)
	if chipOuter <= 0 && chipInner > 0 {
		return 1.0, 1.0, 1.0, 1.0
	}

	// Inner chip core: soft dark-blue recess + luminous emerald-mint clean die
	if chipInner <= 0 {
		r = lerp(r, 0.06, 0.45)
		g = lerp(g, 0.16, 0.45)
		b = lerp(b, 0.44, 0.45)

		die := sdRoundRect(u, v, 0.21, 0.21, 0.06)
		if die <= 0 {
			dt := clamp01((v + 0.21) / 0.42)
			return lerp(0.28, 0.14, dt), lerp(0.92, 0.78, dt), lerp(0.68, 0.54, dt), 1.0
		}
	}

	return r, g, b, 1.0
}

func sdRoundRect(x, y, hx, hy, r float64) float64 {
	qx := math.Abs(x) - (hx - r)
	qy := math.Abs(y) - (hy - r)
	dx := math.Max(qx, 0)
	dy := math.Max(qy, 0)
	return math.Hypot(dx, dy) + math.Min(math.Max(qx, qy), 0) - r
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
