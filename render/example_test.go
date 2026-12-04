package render_test

import (
	"fmt"
	"image"
	"image/draw"
	"os"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/render"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

func ExampleNewFace() {
	data, err := os.ReadFile("../testdata/source-serif-4/SourceSerif4-Regular.ttf")
	if err != nil {
		panic(err)
	}

	source, err := fonts.Decode(data)
	if err != nil {
		panic(err)
	}

	face, err := render.NewFace(source, render.Options{PixelsPerEm: 32})
	if err != nil {
		panic(err)
	}

	defer face.Close()

	canvas := image.NewRGBA(image.Rect(0, 0, 320, 80))

	draw.Draw(canvas, canvas.Bounds(), image.White, image.Point{}, draw.Src)

	drawer := font.Drawer{
		Dst:  canvas,
		Src:  image.Black,
		Face: face,
		Dot:  fixed.P(16, 48),
	}

	drawer.DrawString("Hello, outlines!")

	fmt.Println(canvas.Bounds(), drawer.Dot.X > fixed.I(16))
	// Output: (0,0)-(320,80) true
}
