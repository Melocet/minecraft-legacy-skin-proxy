package main

import (
	"image"
	"image/color"
	"testing"
)

func px(v uint8) color.NRGBA { return color.NRGBA{v, 0, 0, 255} }

func TestClassicKeepsTopHalf(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	src.SetNRGBA(10, 10, px(1)) // head
	src.SetNRGBA(20, 40, px(2)) // jacket, should land on the body at (20, 24)
	src.SetNRGBA(20, 50, px(3)) // left leg, dropped

	out := toLegacySkin(src, false)
	if out.Bounds() != image.Rect(0, 0, 64, 32) {
		t.Fatalf("size %v, want 64x32", out.Bounds())
	}
	if got := out.NRGBAAt(10, 10); got != px(1) {
		t.Errorf("head pixel %v", got)
	}
	if got := out.NRGBAAt(20, 24); got != px(2) {
		t.Errorf("jacket not merged onto body: %v", got)
	}
}

func TestOldFormatPassesThrough(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	src.SetNRGBA(63, 31, px(9))
	if got := toLegacySkin(src, false).NRGBAAt(63, 31); got != px(9) {
		t.Errorf("64x32 skin changed: %v", got)
	}
}

func TestSlimArmIsWidened(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	// Slim right arm front face is x 44..46, y 20..31. Give each column its own value.
	for y := 20; y < 32; y++ {
		for i := 0; i < 3; i++ {
			src.SetNRGBA(44+i, y, px(uint8(10+i)))
		}
		// slim back face x 51..53
		for i := 0; i < 3; i++ {
			src.SetNRGBA(51+i, y, px(uint8(20+i)))
		}
	}
	out := toLegacySkin(src, true)
	front := []uint8{10, 11, 11, 12}
	back := []uint8{20, 21, 21, 22}
	for i := 0; i < 4; i++ {
		if got := out.NRGBAAt(44+i, 25); got != px(front[i]) {
			t.Errorf("front column %d = %v, want %v", i, got, front[i])
		}
		if got := out.NRGBAAt(52+i, 25); got != px(back[i]) {
			t.Errorf("back column %d = %v, want %v", i, got, back[i])
		}
	}
}

func TestParsePath(t *testing.T) {
	cases := []struct {
		path, kind, name string
		ok               bool
	}{
		{"/MinecraftSkins/Notch.png", "skin", "Notch", true},
		{"/MinecraftCloaks/jeb_.png", "cape", "jeb_", true},
		{"/MinecraftSkins/../x.png", "", "", false},
		{"/MinecraftSkins/waytoolongname12345.png", "", "", false},
		{"/other", "", "", false},
	}
	for _, c := range cases {
		kind, name, ok := parsePath(c.path)
		if kind != c.kind || name != c.name || ok != c.ok {
			t.Errorf("%s: got %q %q %v", c.path, kind, name, ok)
		}
	}
}
