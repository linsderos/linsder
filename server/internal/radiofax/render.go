package radiofax

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

// RenderParams controls lossless C11 re-rendering from raw.u8.
type RenderParams struct {
	IOC      int     `json:"ioc"`
	LPM      int     `json:"lpm"`
	SlantPPM float64 `json:"slant_ppm"`
	ShiftPct float64 `json:"shift_pct"`
	Invert   bool    `json:"invert"`
	Contrast float64 `json:"contrast"`
}

// RenderChart invokes `wefaxdecode render` to produce a P5 PGM, then writes chart.png and thumb.jpg.
func RenderChart(ctx context.Context, rawPath, outDir string, rawRate int, p RenderParams) (w, h int, err error) {
	if rawRate <= 0 {
		rawRate = 6000
	}
	if p.IOC != 288 && p.IOC != 576 {
		p.IOC = 576
	}
	if p.LPM != 60 && p.LPM != 90 && p.LPM != 120 && p.LPM != 240 {
		p.LPM = 120
	}
	if p.Contrast <= 0.1 || p.Contrast > 4.0 {
		p.Contrast = 1.0
	}
	if p.SlantPPM < -2000 || p.SlantPPM > 2000 {
		p.SlantPPM = 0
	}
	pgmPath := filepath.Join(outDir, "preview_render.pgm")
	defer os.Remove(pgmPath)

	inv := "0"
	if p.Invert {
		inv = "1"
	}
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(rctx, "wefaxdecode", "render",
		"--in-raw", rawPath,
		"--out-pgm", pgmPath,
		"--raw-rate", strconv.Itoa(rawRate),
		"--ioc", strconv.Itoa(p.IOC),
		"--lpm", strconv.Itoa(p.LPM),
		"--slant-ppm", strconv.FormatFloat(p.SlantPPM, 'f', 2, 64),
		"--shift-pct", strconv.FormatFloat(p.ShiftPct, 'f', 2, 64),
		"--invert", inv,
		"--contrast", strconv.FormatFloat(p.Contrast, 'f', 2, 64),
	)
	if out, cerr := cmd.CombinedOutput(); cerr != nil {
		return 0, 0, fmt.Errorf("wefaxdecode render failed: %v %s", cerr, strings.TrimSpace(string(out)))
	}
	return PGMToPNGAndThumb(pgmPath, filepath.Join(outDir, "chart.png"), filepath.Join(outDir, "thumb.jpg"), 480)
}

// PGMToPNGAndThumb converts a P5 8-bit grayscale PGM into PNG and a scaled JPEG thumbnail.
func PGMToPNGAndThumb(pgmPath, pngPath, thumbPath string, thumbWidth int) (int, int, error) {
	img, err := readPGM(pgmPath)
	if err != nil {
		return 0, 0, err
	}
	tmpPNG := pngPath + ".tmp"
	f, err := os.Create(tmpPNG)
	if err != nil {
		return 0, 0, err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPNG)
		return 0, 0, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPNG)
		return 0, 0, err
	}
	if err := os.Rename(tmpPNG, pngPath); err != nil {
		_ = os.Remove(tmpPNG)
		return 0, 0, err
	}
	if thumbPath != "" && thumbWidth > 0 {
		_ = writeThumb(img, thumbPath, thumbWidth)
	}
	b := img.Bounds()
	return b.Dx(), b.Dy(), nil
}

func readPGM(path string) (*image.Gray, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	tok := func() (string, error) {
		for {
			b, err := br.ReadByte()
			if err != nil {
				return "", err
			}
			if b == '#' {
				_, _ = br.ReadBytes('\n')
				continue
			}
			if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
				continue
			}
			buf := []byte{b}
			for {
				c, err := br.ReadByte()
				if err != nil {
					if errors.Is(err, io.EOF) {
						return string(buf), nil
					}
					return "", err
				}
				if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
					return string(buf), nil
				}
				buf = append(buf, c)
			}
		}
	}
	magic, err := tok()
	if err != nil || magic != "P5" {
		return nil, fmt.Errorf("expected P5 PGM, got %q", magic)
	}
	ws, err := tok()
	if err != nil {
		return nil, err
	}
	hs, err := tok()
	if err != nil {
		return nil, err
	}
	ms, err := tok()
	if err != nil {
		return nil, err
	}
	w, _ := strconv.Atoi(ws)
	h, _ := strconv.Atoi(hs)
	maxv, _ := strconv.Atoi(ms)
	if w <= 0 || h <= 0 || w > 4096 || h > 4096 || maxv != 255 {
		return nil, fmt.Errorf("invalid PGM dimensions %dx%d max=%d", w, h, maxv)
	}
	pix := make([]byte, w*h)
	if _, err := io.ReadFull(br, pix); err != nil {
		return nil, err
	}
	return &image.Gray{Pix: pix, Stride: w, Rect: image.Rect(0, 0, w, h)}, nil
}

func writeThumb(src image.Image, dst string, width int) error {
	b := src.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return errors.New("empty image")
	}
	h := b.Dy() * width / b.Dx()
	if h < 1 {
		h = 1
	}
	out := image.NewRGBA(image.Rect(0, 0, width, h))
	draw.ApproxBiLinear.Scale(out, out.Bounds(), src, b, draw.Over, nil)
	tmp := dst + ".tmp"
	o, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(o, out, &jpeg.Options{Quality: 82}); err != nil {
		_ = o.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := o.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
