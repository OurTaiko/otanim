package main

import (
	"image"
	"image/color"
	"image/gif"
	"reflect"
	"testing"

	"ourtaiko.org/otanim"
)

func TestParseClip(t *testing.T) {
	cases := []struct {
		in    string
		alone bool
		want  clipSpec
	}{
		{"a.gif", true, clipSpec{"idle", "a.gif", true}},
		{"gogo=b.gif", false, clipSpec{"gogo", "b.gif", true}},
		{"happy = c.gif:once", false, clipSpec{"happy", "c.gif", false}},
	}
	for _, c := range cases {
		got, err := parseClip(c.in, c.alone)
		if err != nil || got != c.want {
			t.Errorf("parseClip(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"a.gif", "=a.gif", "idle="} {
		if _, err := parseClip(bad, false); err == nil {
			t.Errorf("parseClip(%q) took it", bad)
		}
	}
}

// A 20x10 GIF: a red square on the left for 4/100 s, on the right for 8/100 s (a frame that
// holds only the square and clears it afterwards), then on the left again for 4/100 s.
func squares() *gif.GIF {
	pal := color.Palette{color.Transparent, color.NRGBA{255, 0, 0, 255}}
	square := func(x int) *image.Paletted {
		img := image.NewPaletted(image.Rect(x, 2, x+6, 8), pal)
		for i := range img.Pix {
			img.Pix[i] = 1
		}
		return img
	}
	return &gif.GIF{
		Image:    []*image.Paletted{square(1), square(12), square(1)},
		Delay:    []int{4, 8, 4},
		Disposal: []byte{gif.DisposalBackground, gif.DisposalBackground, gif.DisposalBackground},
		Config:   image.Config{Width: 20, Height: 10},
	}
}

func TestClip(t *testing.T) {
	b := &baker{byPicture: map[string]int{}}
	if err := b.clip(clipSpec{"idle", "a.gif", true}, squares(), 1.2); err != nil {
		t.Fatal(err)
	}
	if err := b.clip(clipSpec{"happy", "a.gif", false}, squares(), 0); err != nil {
		t.Fatal(err)
	}
	file, err := b.file("squares", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := file.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := otanim.Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	// Two pictures, however many frames and clips show them.
	if len(back.Parts) != 2 || !back.Premultiplied {
		t.Fatalf("%d parts, premultiplied %v", len(back.Parts), back.Premultiplied)
	}
	// The squares cover x 1..18 and, 2 to 8 down from the top of 10, y 2..8 up from the bottom.
	if back.View != [4]float32{0, 1, 19, 9} {
		t.Fatalf("view %v", back.View)
	}
	parts := func(c *otanim.Clip) []int {
		var out []int
		for _, f := range c.Frames {
			out = append(out, f.Draws[0].Part)
		}
		return out
	}
	// Steps of 4/100 s: the 8/100 s frame takes two. Four frames in 1.2 s.
	idle := back.Clip("idle")
	if !reflect.DeepEqual(parts(idle), []int{0, 1, 1, 0}) || !idle.Loop || idle.Duration() != 1.2 {
		t.Fatalf("idle %v, %v s", parts(idle), idle.Duration())
	}
	// A one-shot keeps the GIF's speed here, its last picture staying its 4/100 s.
	happy := back.Clip("happy")
	if !reflect.DeepEqual(parts(happy), []int{0, 1, 1, 0, 0}) || happy.Loop || happy.FPS != 25 {
		t.Fatalf("happy %v at %v fps", parts(happy), happy.FPS)
	}
	if got := idle.Frames[1].Draws[0].Vertices; !reflect.DeepEqual(got, []float32{12, 2, 12, 8, 18, 8, 18, 2}) {
		t.Fatalf("the right square is at %v", got)
	}
}
