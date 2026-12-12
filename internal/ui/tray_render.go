package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
)

// TrayRenderInput bundles all inputs that affect the visual pixels of a tray icon.
type TrayRenderInput struct {
	Percent        int
	WarningPercent int
	DangerPercent  int
	TaskbarDark    bool
	Style          TrayStyleConfig
	Size           int // Output pixel size (default 32 for sharp HiDPI Windows tray)
}

// RenderTrayIconImage renders a clean, minimalist anti-aliased tray icon using
// vector signed-distance-field (SDF) digits at 4x supersampling.
func RenderTrayIconImage(in TrayRenderInput) *image.NRGBA {
	size := in.Size
	if size <= 0 {
		size = 32
	}
	pct := in.Percent
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}

	// Render directly in continuous floating-point pixel coordinates with 2x2
	// subpixel supersampling per pixel for silky-smooth curves and crisp edges.
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))

	level := ClassifyLevel(float64(pct), in.WarningPercent, in.DangerPercent)
	accent := resolveLevelRGBA(level, in.Style)
	textCol := parseRGBA(in.Style.TextColor, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	bgCol := parseRGBA(in.Style.BackgroundColor, color.NRGBA{R: 31, G: 41, B: 55, A: 255})

	var fillBg color.NRGBA
	var drawFill bool
	var fg color.NRGBA

	if in.Style.TransparentBg {
		drawFill = false
		if in.Style.UseColors {
			fg = adaptForTaskbar(accent, in.TaskbarDark)
		} else if IsValidHexColor(in.Style.TextColor) {
			fg = adaptForTaskbar(textCol, in.TaskbarDark)
		} else if in.TaskbarDark {
			fg = color.NRGBA{R: 241, G: 245, B: 249, A: 255}
		} else {
			fg = color.NRGBA{R: 15, G: 23, B: 42, A: 255}
		}
	} else {
		drawFill = true
		if in.Style.UseColors {
			fillBg = accent
		} else {
			fillBg = bgCol
		}
		if IsValidHexColor(in.Style.TextColor) {
			fg = textCol
		} else {
			fg = contrastInk(fillBg)
		}
	}

	radius := 0.0
	if in.Style.RoundedCorners {
		r := in.Style.CornerRadius
		if r < 0 {
			r = 0
		}
		if r > 14 {
			r = 14
		}
		radius = float64(r) * float64(size) / 32.0
	}

	borderWidth := 0.0
	var borderCol color.NRGBA
	if in.Style.ShowBorder {
		// Subtle, crisp hairline border (~1.1px at 32px icon size).
		borderWidth = math.Max(1.0, float64(size)/28.0)
		if in.Style.TransparentBg {
			borderCol = fg
			borderCol.A = 165
		} else {
			borderCol = lightenOrDarken(fillBg, 0.22)
			borderCol.A = 210
		}
	}

	if drawFill || borderWidth > 0 {
		drawRoundedPlate(dst, fillBg, drawFill, borderCol, borderWidth, radius)
	}

	if in.Style.ShowPercent {
		text := strconv.Itoa(pct)
		drawVectorDigits(dst, text, fg, in.Style.FontStyle, !in.Style.TransparentBg || in.Style.ShowBorder)
	} else {
		drawMinimalBar(dst, pct, fg)
	}

	return dst
}

// RenderTrayIconPNG encodes the rendered tray icon as PNG bytes for mygo.Tray.SetIcon.
func RenderTrayIconPNG(in TrayRenderInput) ([]byte, error) {
	img := RenderTrayIconImage(in)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode tray icon png: %w", err)
	}
	return buf.Bytes(), nil
}

// trayCacheKey returns a comparable key so tray icons only re-encode when visual state changes.
func trayCacheKey(in TrayRenderInput) string {
	return fmt.Sprintf("%d|%d|%d|%t|%d|%t|%t|%s|%s|%s|%s|%s|%t|%t|%d|%t|%s",
		in.Percent, in.WarningPercent, in.DangerPercent, in.TaskbarDark, in.Size,
		in.Style.ShowPercent, in.Style.UseColors,
		in.Style.TextColor, in.Style.BackgroundColor,
		in.Style.NormalColor, in.Style.WarningColor, in.Style.DangerColor,
		in.Style.TransparentBg, in.Style.RoundedCorners, in.Style.CornerRadius,
		in.Style.ShowBorder, in.Style.FontStyle,
	)
}

func resolveLevelRGBA(lvl UsageLevel, st TrayStyleConfig) color.NRGBA {
	switch lvl {
	case LevelDanger:
		return parseRGBA(st.DangerColor, color.NRGBA{R: 220, G: 38, B: 38, A: 255})
	case LevelWarning:
		return parseRGBA(st.WarningColor, color.NRGBA{R: 217, G: 119, B: 6, A: 255})
	default:
		return parseRGBA(st.NormalColor, color.NRGBA{R: 47, G: 133, B: 90, A: 255})
	}
}

// adaptForTaskbar keeps transparent-background tray digits crisp and legible
// against both dark and light Windows taskbars while preserving the chosen hue.
func adaptForTaskbar(c color.NRGBA, taskbarDark bool) color.NRGBA {
	luma := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	if taskbarDark && luma < 145 {
		t := clamp01((165.0 - luma) / 180.0)
		return mixRGBA(c, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, t*0.42)
	}
	if !taskbarDark && luma > 165 {
		t := clamp01((luma - 135.0) / 160.0)
		return mixRGBA(c, color.NRGBA{R: 15, G: 23, B: 42, A: 255}, t*0.45)
	}
	return c
}

func mixRGBA(a, b color.NRGBA, t float64) color.NRGBA {
	t = clamp01(t)
	lerp := func(x, y uint8) uint8 {
		return uint8(math.Round(float64(x)*(1-t) + float64(y)*t))
	}
	return color.NRGBA{
		R: lerp(a.R, b.R),
		G: lerp(a.G, b.G),
		B: lerp(a.B, b.B),
		A: a.A,
	}
}

func parseRGBA(hex string, fallback color.NRGBA) color.NRGBA {
	if !IsValidHexColor(hex) {
		return fallback
	}
	r, err1 := strconv.ParseUint(hex[1:3], 16, 8)
	g, err2 := strconv.ParseUint(hex[3:5], 16, 8)
	b, err3 := strconv.ParseUint(hex[5:7], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return fallback
	}
	return color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}
}

func contrastInk(bg color.NRGBA) color.NRGBA {
	luma := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
	if luma > 160 {
		return color.NRGBA{R: 15, G: 23, B: 42, A: 255}
	}
	return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
}

func lightenOrDarken(c color.NRGBA, amount float64) color.NRGBA {
	luma := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	if luma > 140 {
		return mixRGBA(c, color.NRGBA{R: 0, G: 0, B: 0, A: 255}, amount)
	}
	return mixRGBA(c, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, amount)
}

// drawRoundedPlate fills an anti-aliased rounded rectangle and optional hairline border.
func drawRoundedPlate(img *image.NRGBA, fill color.NRGBA, doFill bool, border color.NRGBA, borderW, radius float64) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	inset := math.Max(0.75, w*0.04)
	halfW := (w - 2*inset) / 2.0
	halfH := (h - 2*inset) / 2.0
	cx, cy := w/2.0, h/2.0
	r := math.Min(radius, math.Min(halfW, halfH))

	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			px := float64(x) + 0.5 - cx
			py := float64(y) + 0.5 - cy
			dist := roundedBoxSDF(px, py, halfW, halfH, r)
			if dist > 0.75 {
				continue
			}
			outerAlpha := smoothstep(0.6, -0.6, dist)
			if borderW > 0 && dist > -borderW-0.6 {
				innerMask := smoothstep(0.6, -0.6, dist+borderW)
				if doFill {
					col := blendOver(fill, border, 1.0-innerMask)
					col.A = uint8(math.Round(float64(col.A) * outerAlpha))
					img.SetNRGBA(x, y, col)
				} else {
					ringAlpha := outerAlpha * (1.0 - innerMask)
					if ringAlpha > 0 {
						col := border
						col.A = uint8(math.Round(float64(col.A) * ringAlpha))
						img.SetNRGBA(x, y, col)
					}
				}
			} else if doFill {
				col := fill
				col.A = uint8(math.Round(float64(col.A) * outerAlpha))
				img.SetNRGBA(x, y, col)
			}
		}
	}
}

func roundedBoxSDF(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - bx + r
	qy := math.Abs(py) - by + r
	outside := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	inside := math.Min(math.Max(qx, qy), 0)
	return outside + inside - r
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func smoothstep(edge0, edge1, x float64) float64 {
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3 - 2*t)
}

func blendOver(dst, src color.NRGBA, srcScale float64) color.NRGBA {
	sa := (float64(src.A) / 255.0) * clamp01(srcScale)
	da := float64(dst.A) / 255.0
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return color.NRGBA{}
	}
	r := (float64(src.R)*sa + float64(dst.R)*da*(1-sa)) / outA
	g := (float64(src.G)*sa + float64(dst.G)*da*(1-sa)) / outA
	b := (float64(src.B)*sa + float64(dst.B)*da*(1-sa)) / outA
	return color.NRGBA{
		R: uint8(math.Round(r)),
		G: uint8(math.Round(g)),
		B: uint8(math.Round(b)),
		A: uint8(math.Round(outA * 255.0)),
	}
}

// --- Minimalist SDF vector digit renderer ---

type glyphMetrics struct {
	boxH      float64 // Glyph height as fraction of icon size
	aspect    float64 // Glyph width / height
	gapRatio  float64 // Inter-digit gap / glyph height
	strokeRel float64 // Half-stroke radius relative to glyph height
	classic   bool    // Slightly squarer corners for Classic style
}

func metricsForStyle(style TrayFontStyle, digits int, framed bool) glyphMetrics {
	// Framed icons (solid plate or border) keep extra breathing room inside the plate.
	scale := 1.0
	if framed {
		scale = 0.80
	} else {
		scale = 0.90
	}

	var m glyphMetrics
	switch style {
	case TrayFontCompactMono:
		// Ultra-clean light monospaced numerals.
		m = glyphMetrics{boxH: 0.72 * scale, aspect: 0.50, gapRatio: 0.14, strokeRel: 0.068}
	case TrayFontClassic:
		// Crisp geometric square-cornered classic numerals.
		m = glyphMetrics{boxH: 0.70 * scale, aspect: 0.54, gapRatio: 0.15, strokeRel: 0.080, classic: true}
	default:
		// Clean modern sans-serif (default): slender, balanced, high legibility.
		m = glyphMetrics{boxH: 0.72 * scale, aspect: 0.54, gapRatio: 0.15, strokeRel: 0.078}
	}

	if digits >= 3 {
		// Fit "100" cleanly without crowding or clipping.
		m.boxH *= 0.82
		m.aspect = 0.43
		m.gapRatio = 0.11
		m.strokeRel *= 0.92
	}
	return m
}

func drawVectorDigits(img *image.NRGBA, text string, fg color.NRGBA, style TrayFontStyle, framed bool) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	n := len(text)
	if n == 0 {
		return
	}

	m := metricsForStyle(style, n, framed)
	glyphH := h * m.boxH
	glyphW := glyphH * m.aspect
	gap := glyphH * m.gapRatio

	// Ensure total width stays comfortably inside safe horizontal margins.
	maxW := w * 0.88
	if framed {
		maxW = w * 0.78
	}
	totalW := float64(n)*glyphW + float64(n-1)*gap
	if totalW > maxW {
		shrink := maxW / totalW
		glyphW *= shrink
		glyphH *= shrink
		gap *= shrink
		totalW = maxW
	}

	// Half-stroke in pixels (minimum 0.78px so small 16px icons never vanish).
	halfStroke := math.Max(0.78, glyphH*m.strokeRel)
	aa := 0.55 // Crisp subpixel anti-alias transition band in pixels

	startX := (w - totalW) / 2.0
	startY := (h - glyphH) / 2.0

	// 2x2 rotated-grid supersampling offsets per output pixel for ultra-clean curves.
	offsets := [4][2]float64{
		{0.25, 0.25},
		{0.75, 0.25},
		{0.25, 0.75},
		{0.75, 0.75},
	}

	for i := 0; i < n; i++ {
		ch := text[i]
		if ch < '0' || ch > '9' {
			continue
		}
		d := int(ch - '0')
		gx0 := startX + float64(i)*(glyphW+gap)
		gy0 := startY

		// Tight pixel bounding box around this digit including stroke & AA halo.
		pad := int(math.Ceil(halfStroke + aa + 1.5))
		minX := max(0, int(math.Floor(gx0))-pad)
		maxX := min(b.Dx(), int(math.Ceil(gx0+glyphW))+pad)
		minY := max(0, int(math.Floor(gy0))-pad)
		maxY := min(b.Dy(), int(math.Ceil(gy0+glyphH))+pad)

		for y := minY; y < maxY; y++ {
			for x := minX; x < maxX; x++ {
				var cov float64
				for _, off := range offsets {
					px := float64(x) + off[0]
					py := float64(y) + off[1]
					// Normalized coordinates inside the digit's inner stroke box:
					// u in [0, aspect], v in [0, 1].
					u := (px - gx0) / glyphH
					v := (py - gy0) / glyphH
					distNorm := digitSDF(d, u, v, m.aspect, m.classic)
					distPx := distNorm*glyphH - halfStroke
					cov += smoothstep(aa, -aa, distPx)
				}
				cov *= 0.25
				if cov <= 0.004 {
					continue
				}
				dst := img.NRGBAAt(x, y)
				img.SetNRGBA(x, y, blendOver(dst, fg, cov))
			}
		}
	}
}

// digitSDF returns the unsigned distance from (u, v) to the centerline of digit d,
// where u spans [0, aw] and v spans [0, 1].
func digitSDF(d int, u, v, aw float64, classic bool) float64 {
	// Keep stroke centerlines inset slightly so outer caps stay within [0, aw] x [0, 1].
	x0, x1 := 0.06*aw, 0.94*aw
	y0, y1 := 0.06, 0.94
	xm := (x0 + x1) * 0.5
	ym := (y0 + y1) * 0.5
	hw := (x1 - x0) * 0.5
	hh := (y1 - y0) * 0.5

	cornerR := hw * 0.85
	if classic {
		cornerR = hw * 0.32
	}

	switch d {
	case 0:
		return math.Abs(roundedBoxSDF(u-xm, v-ym, hw, hh, cornerR))

	case 1:
		// Crisp minimalist "1": centered-right stem + subtle upper-left beak.
		stemX := xm + hw*0.14
		s1 := sdSegment(u, v, stemX, y0, stemX, y1)
		s2 := sdSegment(u, v, stemX-hw*0.58, y0+0.17, stemX, y0)
		return math.Min(s1, s2)

	case 2:
		if classic {
			d1 := sdSegment(u, v, x0, y0, x1, y0)
			d2 := sdSegment(u, v, x1, y0, x1, ym)
			d3 := sdSegment(u, v, x1, ym, x0, ym)
			d4 := sdSegment(u, v, x0, ym, x0, y1)
			d5 := sdSegment(u, v, x0, y1, x1, y1)
			return minFloats(d1, d2, d3, d4, d5)
		}
		// Smooth top arch + clean diagonal sweep + flat base.
		rx := hw
		ry := 0.21
		cy := y0 + ry
		topArc := sdEllipseArc(u-xm, v-cy, rx, ry, math.Pi*1.05, math.Pi*2.12)
		// Right shoulder of arch connects smoothly to bottom-left corner.
		sx := xm + rx*math.Cos(math.Pi*2.12)
		sy := cy + ry*math.Sin(math.Pi*2.12)
		diag := sdSegment(u, v, sx, sy, x0, y1)
		base := sdSegment(u, v, x0, y1, x1, y1)
		return minFloats(topArc, diag, base)

	case 3:
		if classic {
			d1 := sdSegment(u, v, x0, y0, x1, y0)
			d2 := sdSegment(u, v, x1, y0, x1, y1)
			d3 := sdSegment(u, v, x0+hw*0.25, ym, x1, ym)
			d4 := sdSegment(u, v, x0, y1, x1, y1)
			return minFloats(d1, d2, d3, d4)
		}
		rTopY := (ym - y0) * 0.5
		rBotY := (y1 - ym) * 0.5
		topArc := sdEllipseArc(u-xm, v-(y0+rTopY), hw*0.92, rTopY, -math.Pi*0.88, math.Pi*0.50)
		botArc := sdEllipseArc(u-xm, v-(ym+rBotY), hw, rBotY, -math.Pi*0.50, math.Pi*0.90)
		midBar := sdSegment(u, v, xm-hw*0.18, ym, xm, ym)
		return minFloats(topArc, botArc, midBar)

	case 4:
		barY := y0 + (y1-y0)*0.66
		stemX := x0 + (x1-x0)*0.72
		s1 := sdSegment(u, v, stemX, y0, stemX, y1)
		s2 := sdSegment(u, v, stemX, y0, x0, barY)
		s3 := sdSegment(u, v, x0, barY, x1, barY)
		return minFloats(s1, s2, s3)

	case 5:
		if classic {
			d1 := sdSegment(u, v, x1, y0, x0, y0)
			d2 := sdSegment(u, v, x0, y0, x0, ym)
			d3 := sdSegment(u, v, x0, ym, x1, ym)
			d4 := sdSegment(u, v, x1, ym, x1, y1)
			d5 := sdSegment(u, v, x1, y1, x0, y1)
			return minFloats(d1, d2, d3, d4, d5)
		}
		top := sdSegment(u, v, x0+hw*0.08, y0, x1-hw*0.04, y0)
		left := sdSegment(u, v, x0+hw*0.08, y0, x0+hw*0.04, ym-0.02)
		ry := (y1 - (ym - 0.05)) * 0.5
		cy := y1 - ry
		belly := sdEllipseArc(u-xm, v-cy, hw, ry, -math.Pi*0.72, math.Pi*0.92)
		return minFloats(top, left, belly)

	case 6:
		if classic {
			d1 := sdSegment(u, v, x1, y0, x0, y0)
			d2 := sdSegment(u, v, x0, y0, x0, y1)
			d3 := sdSegment(u, v, x0, y1, x1, y1)
			d4 := sdSegment(u, v, x1, y1, x1, ym)
			d5 := sdSegment(u, v, x1, ym, x0, ym)
			return minFloats(d1, d2, d3, d4, d5)
		}
		ry := (y1 - ym) * 0.52
		cy := y1 - ry
		loop := math.Abs(roundedBoxSDF(u-xm, v-cy, hw, ry, math.Min(hw, ry)*0.92))
		// Smooth curved spine from top-right to the left side of the loop.
		spine := sdQuadBezier(u, v, x0+hw*1.65, y0+0.02, x0-hw*0.02, y0+0.12, x0, cy)
		return math.Min(loop, spine)

	case 7:
		top := sdSegment(u, v, x0, y0, x1, y0)
		diag := sdSegment(u, v, x1, y0, x0+hw*0.42, y1)
		return math.Min(top, diag)

	case 8:
		if classic {
			outer := math.Abs(roundedBoxSDF(u-xm, v-ym, hw, hh, cornerR))
			mid := sdSegment(u, v, x0, ym, x1, ym)
			return math.Min(outer, mid)
		}
		rTopY := (ym - y0) * 0.5
		rBotY := (y1 - ym) * 0.5
		topR := math.Min(hw*0.90, rTopY)
		botR := math.Min(hw, rBotY)
		topLoop := math.Abs(roundedBoxSDF(u-xm, v-(y0+rTopY), hw*0.90, rTopY, topR*0.94))
		botLoop := math.Abs(roundedBoxSDF(u-xm, v-(ym+rBotY), hw, rBotY, botR*0.94))
		return math.Min(topLoop, botLoop)

	case 9:
		if classic {
			d1 := sdSegment(u, v, x0, y1, x1, y1)
			d2 := sdSegment(u, v, x1, y1, x1, y0)
			d3 := sdSegment(u, v, x1, y0, x0, y0)
			d4 := sdSegment(u, v, x0, y0, x0, ym)
			d5 := sdSegment(u, v, x0, ym, x1, ym)
			return minFloats(d1, d2, d3, d4, d5)
		}
		ry := (ym - y0) * 0.52
		cy := y0 + ry
		loop := math.Abs(roundedBoxSDF(u-xm, v-cy, hw, ry, math.Min(hw, ry)*0.92))
		spine := sdQuadBezier(u, v, x1, cy, x1+hw*0.02, y1-0.12, x0+hw*0.35, y1-0.02)
		return math.Min(loop, spine)
	}
	return 10.0
}

func sdSegment(px, py, ax, ay, bx, by float64) float64 {
	pax, pay := px-ax, py-ay
	bax, bay := bx-ax, by-ay
	denom := bax*bax + bay*bay
	if denom <= 1e-12 {
		return math.Hypot(pax, pay)
	}
	h := clamp01((pax*bax + pay*bay) / denom)
	return math.Hypot(pax-bax*h, pay-bay*h)
}

// sdEllipseArc approximates the distance to an elliptical arc sampled into
// smooth chord segments (fast and exact at tray icon scales).
func sdEllipseArc(px, py, rx, ry, a0, a1 float64) float64 {
	const steps = 14
	minD := 1e9
	prevX := rx * math.Cos(a0)
	prevY := ry * math.Sin(a0)
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		a := a0 + (a1-a0)*t
		curX := rx * math.Cos(a)
		curY := ry * math.Sin(a)
		if d := sdSegment(px, py, prevX, prevY, curX, curY); d < minD {
			minD = d
		}
		prevX, prevY = curX, curY
	}
	return minD
}

func sdQuadBezier(px, py, x0, y0, cx, cy, x1, y1 float64) float64 {
	const steps = 12
	minD := 1e9
	prevX, prevY := x0, y0
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		mt := 1 - t
		curX := mt*mt*x0 + 2*mt*t*cx + t*t*x1
		curY := mt*mt*y0 + 2*mt*t*cy + t*t*y1
		if d := sdSegment(px, py, prevX, prevY, curX, curY); d < minD {
			minD = d
		}
		prevX, prevY = curX, curY
	}
	return minD
}

func minFloats(vals ...float64) float64 {
	m := vals[0]
	for _, v := range vals[1:] {
		if v < m {
			m = v
		}
	}
	return m
}

func drawMinimalBar(img *image.NRGBA, pct int, fg color.NRGBA) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	barW := w * 0.42
	barH := math.Max(2.0, (h*0.72)*float64(pct)/100.0)
	x0 := (w - barW) / 2.0
	y1 := h * 0.86
	y0 := y1 - barH
	cx, cy := x0+barW/2.0, (y0+y1)/2.0
	hw, hh := barW/2.0, barH/2.0
	r := math.Min(hw, hh) * 0.45

	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			d := roundedBoxSDF(float64(x)+0.5-cx, float64(y)+0.5-cy, hw, hh, r)
			if d > 0.75 {
				continue
			}
			a := smoothstep(0.6, -0.6, d)
			dst := img.NRGBAAt(x, y)
			img.SetNRGBA(x, y, blendOver(dst, fg, a))
		}
	}
}
