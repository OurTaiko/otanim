// gif2otanim packs GIF animations into an .otanim file: every distinct picture becomes a part (a
// rectangle of the texture), and a clip's frames show one of them each. See SPEC.md for the
// format and README.md for use.
package main

import (
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ourtaiko.org/otanim"
	"ourtaiko.org/otanim/internal/picture"
)

// restBPM is the tempo an OurTaiko puchichara's frame rates are for: its players run a clip
// faster or slower by the Don's tempo over this one.
const restBPM = 100

type options struct {
	Output, Name, Preview, Icon            string
	Beats, Seconds                         float64
	Pad, MaxTexture, PreviewSize, IconSize int
}

// clipSpec is one clip to make: its name, the GIF it is and whether it loops.
type clipSpec struct {
	Name, Path string
	Loop       bool
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gif2otanim:", err)
		os.Exit(1)
	}
}

func run() error {
	var o options
	flag.StringVar(&o.Output, "o", "", "the .otanim to write (default: the first GIF's name with .otanim)")
	flag.StringVar(&o.Name, "name", "", "a name kept in the file (default: the first GIF's file name)")
	flag.Float64Var(&o.Beats, "beats", 0, "make each clip last this many beats at 100 BPM, the tempo a puchichara's clips are timed for (0: the GIF's own speed)")
	flag.Float64Var(&o.Seconds, "seconds", 0, "make each clip last this many seconds (0: the GIF's own speed)")
	flag.IntVar(&o.Pad, "pad", 4, "margin around the pictures' bounds, in GIF pixels, for the view")
	flag.IntVar(&o.MaxTexture, "max-texture", 1024, "scale the texture down so neither side is over this many pixels (0: never)")
	flag.StringVar(&o.Preview, "preview", "", "a folder to write each clip's frames (PNG) and playback (GIF) into")
	flag.IntVar(&o.PreviewSize, "preview-size", 256, "preview frame size in pixels")
	flag.StringVar(&o.Icon, "icon", "", "also write the idle clip's first frame here as a PNG icon (for icons/puchi/<id>.png)")
	flag.IntVar(&o.IconSize, "icon-size", 128, "icon size in pixels")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: gif2otanim [flags] idle.gif")
		fmt.Fprintln(os.Stderr, "       gif2otanim [flags] idle=stand.gif gogo=dance.gif happy=jump.gif:once")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		return errors.New("no GIF given")
	}
	if o.Beats < 0 || o.Seconds < 0 || (o.Beats > 0 && o.Seconds > 0) {
		return errors.New("give one of -beats and -seconds, above 0")
	}
	var specs []clipSpec
	for _, arg := range flag.Args() {
		spec, err := parseClip(arg, flag.NArg() == 1)
		if err != nil {
			return err
		}
		specs = append(specs, spec)
	}
	base := strings.TrimSuffix(specs[0].Path, filepath.Ext(specs[0].Path))
	if o.Output == "" {
		o.Output = base + ".otanim"
	}
	if o.Name == "" {
		o.Name = filepath.Base(base)
	}

	b := &baker{byPicture: map[string]int{}}
	seconds := o.Seconds
	if o.Beats > 0 {
		seconds = o.Beats * 60 / restBPM
	}
	for _, spec := range specs {
		f, err := os.Open(spec.Path)
		if err != nil {
			return err
		}
		g, err := gif.DecodeAll(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", spec.Path, err)
		}
		if err := b.clip(spec, g, seconds); err != nil {
			return fmt.Errorf("%s: %w", spec.Path, err)
		}
	}
	file, err := b.file(o.Name, o.Pad, o.MaxTexture)
	if err != nil {
		return err
	}
	encoded, err := file.Encode()
	if err != nil {
		return err
	}
	if dir := filepath.Dir(o.Output); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(o.Output, encoded, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d bytes (texture %d), %d pictures, view %.0f,%.0f to %.0f,%.0f\n",
		o.Output, len(encoded), len(file.Texture), len(file.Parts), file.View[0], file.View[1], file.View[2], file.View[3])
	for i, c := range file.Clips {
		kind := "once"
		if c.Loop {
			kind = "loop"
		}
		fmt.Printf("  clip %-10s %4d frames at %.2f fps (%.3f s, %s) <- %s\n", c.Name, len(c.Frames), c.FPS, c.Duration(), kind, specs[i].Path)
	}
	if o.Preview != "" || o.Icon != "" {
		// Previews and the icon show what was written, read back.
		back, err := otanim.Decode(encoded)
		if err != nil {
			return fmt.Errorf("reading the written file back: %w", err)
		}
		if o.Preview != "" {
			if err := picture.WritePreviews(back, o.Preview, o.PreviewSize); err != nil {
				return err
			}
			fmt.Println("previews in", o.Preview)
		}
		if o.Icon != "" {
			if err := picture.WriteIcon(back, o.Icon, o.IconSize); err != nil {
				return err
			}
			fmt.Println("icon", o.Icon)
		}
	}
	return nil
}

// parseClip reads "name=file.gif", with ":once" at the end for a one-shot. A GIF given alone
// (alone: it is the only one) may go without a name and is "idle".
func parseClip(arg string, alone bool) (clipSpec, error) {
	spec := clipSpec{Loop: true}
	if rest, ok := strings.CutSuffix(arg, ":once"); ok {
		arg, spec.Loop = rest, false
	}
	name, path, named := strings.Cut(arg, "=")
	switch {
	case named:
		spec.Name, spec.Path = strings.TrimSpace(name), strings.TrimSpace(path)
	case alone:
		spec.Name, spec.Path = "idle", arg
	default:
		return spec, fmt.Errorf("%q: with several GIFs each is name=file.gif", arg)
	}
	if spec.Name == "" || spec.Path == "" {
		return spec, fmt.Errorf("%q: a clip is name=file.gif", arg)
	}
	return spec, nil
}

// compose plays a GIF: the whole picture after each of its frames (a frame may hold only what
// changed) and how long each stays, in hundredths of a second.
func compose(g *gif.GIF) ([]*image.NRGBA, []int) {
	bounds := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	for _, img := range g.Image {
		bounds = bounds.Union(img.Bounds())
	}
	canvas := image.NewNRGBA(bounds)
	var pictures []*image.NRGBA
	var delays []int
	for i, img := range g.Image {
		var before *image.NRGBA
		disposal := byte(0)
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			before = cloneNRGBA(canvas)
		}
		draw.Draw(canvas, img.Bounds(), img, img.Bounds().Min, draw.Over)
		pictures = append(pictures, cloneNRGBA(canvas))
		// Browsers play a delay of 0 or 1 as 10: such GIFs were made expecting that.
		delay := 10
		if i < len(g.Delay) && g.Delay[i] > 1 {
			delay = g.Delay[i]
		}
		delays = append(delays, delay)
		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, img.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			canvas = before
		}
	}
	return pictures, delays
}

func cloneNRGBA(img *image.NRGBA) *image.NRGBA {
	out := *img
	out.Pix = append([]uint8(nil), img.Pix...)
	return &out
}

// opaqueBounds is the box of the pixels that show; empty when none do.
func opaqueBounds(img *image.NRGBA) image.Rectangle {
	b := img.Bounds()
	minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X, b.Min.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := img.Pix[(y-b.Min.Y)*img.Stride:]
		for x := b.Min.X; x < b.Max.X; x++ {
			if row[(x-b.Min.X)*4+3] != 0 {
				minX, maxX = min(minX, x), max(maxX, x+1)
				minY, maxY = min(minY, y), max(maxY, y+1)
			}
		}
	}
	if minX >= maxX {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX, maxY)
}

// A pose is one distinct picture, cut to what shows of it.
type pose struct {
	img *image.NRGBA
	box image.Rectangle // where it was in its GIF, y down
	top int             // its GIF's height: the view's y goes up from the GIF's bottom edge
}

// baker collects the clips' pictures, each kept once however many frames and clips show it.
type baker struct {
	poses     []pose
	byPicture map[string]int
	clips     []otanim.Clip
}

// clip adds a GIF as a clip lasting `seconds` (0: as long as the GIF). An .otanim's frames are
// evenly spaced, so the GIF's are laid on the finest grid its delays share, a frame that stays
// longer taking several steps.
func (b *baker) clip(spec clipSpec, g *gif.GIF, seconds float64) error {
	pictures, delays := compose(g)
	if len(pictures) == 0 {
		return errors.New("the GIF has no frames")
	}
	step, total := 0, 0
	for _, d := range delays {
		step = gcd(step, d)
		total += d
	}
	clip := otanim.Clip{Name: spec.Name, Loop: spec.Loop}
	for i, img := range pictures {
		frame := otanim.Frame{}
		if box := opaqueBounds(img); !box.Empty() {
			cut := img.SubImage(box).(*image.NRGBA)
			key := fmt.Sprint(box, img.Bounds().Max.Y, "/") + string(pixels(cut))
			n, ok := b.byPicture[key]
			if !ok {
				n = len(b.poses)
				b.byPicture[key] = n
				b.poses = append(b.poses, pose{img: cut, box: box, top: img.Bounds().Max.Y})
			}
			frame.Draws = []otanim.Draw{{Part: n, Color: [4]uint8{255, 255, 255, 255}}}
		}
		for range delays[i] / step {
			clip.Frames = append(clip.Frames, frame)
		}
	}
	if len(clip.Frames) > 100000 {
		return fmt.Errorf("its delays share no step coarser than %d/100 s: %d frames", step, len(clip.Frames))
	}
	if !spec.Loop {
		// A one-shot ends on its last frame, so one more lets the GIF's last picture stay its time.
		clip.Frames = append(clip.Frames, clip.Frames[len(clip.Frames)-1])
	}
	if seconds <= 0 {
		seconds = float64(total) / 100
	}
	clip.FPS = float32(float64(total/step) / seconds)
	b.clips = append(b.clips, clip)
	return nil
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// pixels is a cut picture's bytes, row after row.
func pixels(img *image.NRGBA) []uint8 {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := make([]uint8, 0, w*h*4)
	for y := 0; y < h; y++ {
		out = append(out, img.Pix[y*img.Stride:y*img.Stride+w*4]...)
	}
	return out
}

// file makes the .otanim of the clips added: the pictures shelf-packed into one premultiplied
// texture no side of which is over maxTexture, a part and its rectangle (in GIF pixels, y up
// from the GIF's bottom edge) for each, and the view around them all.
func (b *baker) file(name string, pad, maxTexture int) (*otanim.File, error) {
	if len(b.poses) == 0 {
		return nil, errors.New("nothing is drawn in any clip")
	}
	// Scaling down averages neighbours together: the gap between two pictures is as wide as
	// it takes for them to stay apart afterwards.
	gap := 2
	width, height, places := pack(b.poses, gap)
	if maxTexture > 0 && max(width, height) > maxTexture {
		gap = 2 * int(math.Ceil(float64(max(width, height))/float64(maxTexture)))
		width, height, places = pack(b.poses, gap)
	}
	atlas := image.NewNRGBA(image.Rect(0, 0, width, height))
	file := &otanim.File{Name: name, Premultiplied: true, Unit: 1, Clips: b.clips}
	view := image.Rectangle{}
	shapes := make([][]float32, len(b.poses))
	for i, p := range b.poses {
		at := places[i]
		w, h := p.box.Dx(), p.box.Dy()
		draw.Draw(atlas, image.Rect(at.X, at.Y, at.X+w, at.Y+h), p.img, p.box.Min, draw.Src)
		u0, v0 := float32(at.X)/float32(width), float32(at.Y)/float32(height)
		u1, v1 := float32(at.X+w)/float32(width), float32(at.Y+h)/float32(height)
		// Bottom left, top left, top right, bottom right.
		file.Parts = append(file.Parts, otanim.Part{Name: fmt.Sprintf("picture/%d", i),
			UVs: []float32{u0, v1, u0, v0, u1, v0, u1, v1}, Indices: []uint16{0, 1, 2, 2, 3, 0}})
		box := image.Rect(p.box.Min.X, p.top-p.box.Max.Y, p.box.Max.X, p.top-p.box.Min.Y)
		x0, y0, x1, y1 := float32(box.Min.X), float32(box.Min.Y), float32(box.Max.X), float32(box.Max.Y)
		shapes[i] = []float32{x0, y0, x0, y1, x1, y1, x1, y0}
		view = view.Union(box)
	}
	for c := range file.Clips {
		for f := range file.Clips[c].Frames {
			draws := file.Clips[c].Frames[f].Draws
			for d := range draws {
				draws[d].Vertices = shapes[draws[d].Part]
			}
		}
	}
	view = view.Inset(-pad)
	file.View = [4]float32{float32(view.Min.X), float32(view.Min.Y), float32(view.Max.X), float32(view.Max.Y)}
	if view.Empty() {
		return nil, errors.New("the view is empty")
	}
	texture, err := picture.EncodePNG(atlas)
	if err != nil {
		return nil, err
	}
	if texture, err = picture.Shrink(texture, maxTexture); err != nil {
		return nil, err
	}
	if file.Texture, err = picture.Premultiply(texture); err != nil {
		return nil, err
	}
	return file, nil
}

// pack shelves the pictures, tallest first, `gap` pixels from each other and from the edges.
// It answers the texture's size and each picture's top left corner.
func pack(poses []pose, gap int) (width, height int, places []image.Point) {
	area, widest := 0, 0
	for _, p := range poses {
		area += (p.box.Dx() + gap) * (p.box.Dy() + gap)
		widest = max(widest, p.box.Dx())
	}
	width = max(widest+2*gap, int(math.Ceil(math.Sqrt(float64(area))*1.15)))
	order := make([]int, len(poses))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return poses[order[i]].box.Dy() > poses[order[j]].box.Dy() })
	places = make([]image.Point, len(poses))
	x, y, shelf := gap, gap, 0
	for _, i := range order {
		w, h := poses[i].box.Dx(), poses[i].box.Dy()
		if x+w+gap > width {
			x, y, shelf = gap, y+shelf+gap, 0
		}
		places[i] = image.Pt(x, y)
		x += w + gap
		shelf = max(shelf, h)
	}
	return width, y + shelf + gap, places
}
