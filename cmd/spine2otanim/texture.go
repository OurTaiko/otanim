package main

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"

	"ourtaiko.org/otanim/spine"
)

// loadPages reads every atlas page (from dir), fills in page sizes the atlas does not give, and
// makes the single texture an .otanim carries: the one page as it is, or the pages stacked top
// to bottom. It answers the PNG and each page's (v offset, v scale) in it.
func loadPages(atlas *spine.Atlas, dir string) ([]byte, map[*spine.AtlasPage][2]float32, error) {
	pageV := map[*spine.AtlasPage][2]float32{}
	if len(atlas.Pages) == 1 {
		p := atlas.Pages[0]
		raw, err := os.ReadFile(filepath.Join(dir, p.Name))
		if err != nil {
			return nil, nil, err
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		if p.Width == 0 {
			p.Width, p.Height = cfg.Width, cfg.Height
		}
		if p.Width != cfg.Width || p.Height != cfg.Height {
			return nil, nil, fmt.Errorf("%s is %dx%d, the atlas says %dx%d", p.Name, cfg.Width, cfg.Height, p.Width, p.Height)
		}
		pageV[p] = [2]float32{0, 1}
		return raw, pageV, nil
	}
	var imgs []image.Image
	w, h := 0, 0
	for _, p := range atlas.Pages {
		raw, err := os.ReadFile(filepath.Join(dir, p.Name))
		if err != nil {
			return nil, nil, err
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		if p.Width == 0 {
			p.Width, p.Height = img.Bounds().Dx(), img.Bounds().Dy()
		}
		imgs = append(imgs, img)
		w = max(w, p.Width)
		h += p.Height
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	y := 0
	for i, p := range atlas.Pages {
		draw.Draw(out, image.Rect(0, y, p.Width, y+p.Height), imgs[i], imgs[i].Bounds().Min, draw.Src)
		pageV[p] = [2]float32{float32(y) / float32(h), float32(p.Height) / float32(h)}
		y += p.Height
	}
	// A region's u was relative to its own page's width.
	for _, p := range atlas.Pages {
		p.Width = w
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), pageV, nil
}
