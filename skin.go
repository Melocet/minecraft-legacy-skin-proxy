package main

import (
	"image"
	"image/draw"
)

// toLegacySkin turns a modern skin (64x64, classic or slim) into the 64x32
// layout that Minecraft 1.7.5 and older understand.
//
// Old clients only have one layer for the body, arms and legs, and they mirror
// the right arm and right leg for the left side. So the second layer (jacket,
// sleeves, pants) is drawn on top of the first one, slim arms are widened to
// 4 pixels, and the bottom half of the texture is dropped.
func toLegacySkin(src image.Image, slim bool) *image.NRGBA {
	b := src.Bounds()
	m := image.NewNRGBA(image.Rect(0, 0, 64, b.Dy()*64/max(b.Dx(), 1)))
	if b.Dx() == 64 {
		draw.Draw(m, m.Bounds(), src, b.Min, draw.Src)
	} else {
		scaleNearest(m, src)
	}

	if m.Bounds().Dy() >= 64 {
		if slim {
			widenSlimArm(m, 40, 16) // right arm
			widenSlimArm(m, 40, 32) // right sleeve
		}
		overlay(m, image.Rect(16, 32, 40, 48), image.Pt(16, 16)) // jacket -> body
		overlay(m, image.Rect(40, 32, 56, 48), image.Pt(40, 16)) // sleeve -> right arm
		overlay(m, image.Rect(0, 32, 16, 48), image.Pt(0, 16))   // pants -> right leg
	}

	out := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	draw.Draw(out, out.Bounds(), m, image.Point{}, draw.Src)
	return out
}

// overlay draws the area r of m on top of the area that starts at dst.
func overlay(m *image.NRGBA, r image.Rectangle, dst image.Point) {
	layer := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(layer, layer.Bounds(), m, r.Min, draw.Src)
	draw.Draw(m, image.Rectangle{dst, dst.Add(r.Size())}, layer, image.Point{}, draw.Over)
}

// widenSlimArm rewrites a 3-pixel-wide (slim) arm texture that starts at
// (ox, oy) into the 4-pixel-wide classic layout. The middle column of each
// 3-wide face is doubled.
func widenSlimArm(m *image.NRGBA, ox, oy int) {
	old := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	draw.Draw(old, old.Bounds(), m, image.Pt(ox, oy), draw.Src)
	draw.Draw(m, image.Rect(ox, oy, ox+16, oy+16), image.Transparent, image.Point{}, draw.Src)

	wide := []int{0, 1, 1, 2}
	same := []int{0, 1, 2, 3}
	faces := []struct {
		srcX, dstX, y, h int
		cols             []int
	}{
		{4, 4, 0, 4, wide},    // top
		{7, 8, 0, 4, wide},    // bottom
		{0, 0, 4, 12, same},   // outer side
		{4, 4, 4, 12, wide},   // front
		{7, 8, 4, 12, same},   // inner side
		{11, 12, 4, 12, wide}, // back
	}
	for _, f := range faces {
		for i, c := range f.cols {
			for y := f.y; y < f.y+f.h; y++ {
				m.SetNRGBA(ox+f.dstX+i, oy+y, old.NRGBAAt(f.srcX+c, y))
			}
		}
	}
}

// scaleNearest scales src into dst. Only used for unusual (HD) textures.
func scaleNearest(dst *image.NRGBA, src image.Image) {
	sb, db := src.Bounds(), dst.Bounds()
	for y := 0; y < db.Dy(); y++ {
		for x := 0; x < db.Dx(); x++ {
			dst.Set(x, y, src.At(sb.Min.X+x*sb.Dx()/db.Dx(), sb.Min.Y+y*sb.Dy()/db.Dy()))
		}
	}
}

// toLegacyCape makes sure a cape is 64x32, the size old clients expect.
func toLegacyCape(src image.Image) *image.NRGBA {
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	if b.Dx() == 64 {
		draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
		return out
	}
	// HD cape: keep the same proportions (cape textures are 2:1 or 64:32 of a larger canvas).
	full := image.NewNRGBA(image.Rect(0, 0, 64, b.Dy()*64/max(b.Dx(), 1)))
	scaleNearest(full, src)
	draw.Draw(out, out.Bounds(), full, image.Point{}, draw.Src)
	return out
}
