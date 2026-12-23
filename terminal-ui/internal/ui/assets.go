package ui

import (
	"errors"
	"fmt"
	"runtime"

	"midnight-royale/internal/art"
)

// Picture sizes in terminal cells.
const (
	sceneColumns = 96
	sceneRows    = 72
	faceColumns  = 28
	faceRows     = 14
	introColumns = 58
	introRows    = 31
)

// LoadAssets opens the art pack and checks that every picture the game can show
// is there, before the terminal enters raw mode. Pictures are unpacked when they
// are first drawn; Validate unpacks them all.
func LoadAssets(artPack []byte) (*Assets, error) {
	pack, err := art.Open(artPack)
	if err != nil {
		return nil, err
	}
	take := func(name string, w, h int) *art.Art {
		a := pack[name]
		if err == nil && (a == nil || a.Width != w || a.Height != h) {
			err = fmt.Errorf("art pack: %s is missing or not %dx%d", name, w, h)
		}
		return a
	}
	a := &Assets{Art: map[string]*art.Art{}, Faces: map[string]*art.Art{}, Collections: map[string]*art.Art{}}
	for _, c := range ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			key := artKey(c.ID, stage)
			a.Art[key] = take("scene/"+key, sceneColumns, sceneRows)
		}
		a.Faces[c.ID] = take("face/"+c.ID, faceColumns, faceRows)
	}
	for _, col := range Collections() {
		a.Collections[col.Art] = take("collection/"+col.Art, collectionColumns-2, collectionRows-2)
	}
	a.Intro = take("intro", introColumns, introRows)
	if err != nil {
		return nil, err
	}
	return a, nil
}

// Validate unpacks every picture and compares it with its checksum.
func (a *Assets) Validate() error {
	pictures := []*art.Art{a.Intro}
	for _, group := range []map[string]*art.Art{a.Art, a.Faces, a.Collections} {
		for _, picture := range group {
			pictures = append(pictures, picture)
		}
	}
	errs := make(chan error)
	next := make(chan *art.Art)
	for range runtime.GOMAXPROCS(0) {
		go func() {
			for picture := range next {
				errs <- picture.Load()
			}
		}()
	}
	go func() {
		for _, picture := range pictures {
			next <- picture
		}
		close(next)
	}()
	var failed error
	for range pictures {
		failed = errors.Join(failed, <-errs)
	}
	return failed
}
