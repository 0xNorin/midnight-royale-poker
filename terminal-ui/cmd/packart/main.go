// Command packart rebuilds assets/art.pack from the source artwork in
// ../players/terminal-artwork. Run it from terminal-ui after changing a picture:
//
//	go run ./cmd/packart
//
// Packing is lossless: every picture is unpacked again and compared.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"midnight-royale/internal/art"
	"midnight-royale/internal/ui"
)

const source = "../players/terminal-artwork"

func main() {
	if err := run("assets/art.pack"); err != nil {
		fmt.Fprintln(os.Stderr, "packart:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	type picture struct {
		name, path string
		framed     bool // the source includes a border that the game draws itself
		packed     *art.Packed
		err        error
	}
	var pictures []*picture
	sceneDirs := map[ui.CollectionID]string{
		ui.CollectionGrandRivieraHotel: "candidate-lanczos-96",
		ui.CollectionAzurePalmsResort:  "azure-palms-resort/candidate-lanczos-96",
		ui.CollectionStarlightLodge:    "starlight-lodge/candidate-lanczos-96",
	}
	for _, c := range ui.ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			scene := fmt.Sprintf("%s%02d", c.ID, stage)
			// The source files spell Lucía with an accent.
			file := strings.Replace(scene, "lucia", "lucía", 1)
			pictures = append(pictures, &picture{name: "scene/" + scene, path: sceneDirs[c.Collection] + "/" + file})
		}
		pictures = append(pictures, &picture{name: "face/" + c.ID, path: "faces/" + c.ID})
	}
	for _, col := range ui.Collections() {
		pictures = append(pictures, &picture{name: "collection/" + col.Art, path: "collections/" + col.Art, framed: true})
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	for _, p := range pictures {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			raw, err := os.ReadFile(filepath.Join(source, p.path+".ans"))
			if err != nil {
				p.err = err
				return
			}
			a, err := art.Parse(string(raw))
			if err != nil {
				p.err = err
				return
			}
			if p.framed {
				a = a.Crop()
			}
			p.packed, p.err = art.Pack(a)
		})
	}
	wg.Wait()

	var pack art.Packer
	for _, p := range pictures {
		if p.err != nil {
			return fmt.Errorf("%s: %w", p.name, p.err)
		}
		if err := pack.Add(p.name, p.packed); err != nil {
			return err
		}
	}
	intro, err := os.ReadFile(filepath.Join(source, "intro/midnight-royale.ans"))
	if err != nil {
		return err
	}
	// The file ends with a line that only resets the colours.
	text := string(intro)
	if i := strings.LastIndexByte(strings.TrimSuffix(text, "\n"), '\n'); i >= 0 && !strings.ContainsAny(text[i:], "▀▄█") {
		text = text[:i+1]
	}
	if err := pack.AddText("intro", text); err != nil {
		return fmt.Errorf("intro: %w", err)
	}
	data := pack.Bytes()
	fmt.Printf("%s: %d pictures, %d bytes\n", out, len(pictures)+1, len(data))
	return os.WriteFile(out, data, 0o644)
}
