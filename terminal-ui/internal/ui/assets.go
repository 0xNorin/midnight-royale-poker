package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"

	"midnight-royale/internal/art"
	"midnight-royale/internal/checkinart"
	"midnight-royale/internal/poseanim"
	"midnight-royale/internal/sfw"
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
	sum := sha256.Sum256(artPack)
	a := &Assets{
		Art:           map[string]*art.Art{},
		Faces:         map[string]*art.Art{},
		Collections:   map[string]*art.Art{},
		ArtPackSHA256: hex.EncodeToString(sum[:]),
		SFWPolicy:     sfw.DefaultPolicy(),
	}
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

// LoadPoses indexes the portrait animation overlay pack and attaches it to a.
// Scene payloads unpack lazily on first gameplay use; Validate checks them all.
func (a *Assets) LoadPoses(posePack []byte) error {
	pack, err := poseanim.Open(posePack)
	if err != nil {
		return err
	}
	for _, c := range ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			key := artKey(c.ID, stage)
			mode := poseanim.ModePortrait
			if stage == 5 {
				mode = poseanim.ModeFinal
			}
			if pack.Scene(key, string(c.Collection), mode) == nil {
				return fmt.Errorf("pose pack: %s (%s, %s) is missing", key, c.Collection, mode)
			}
		}
	}
	a.Poses = pack
	return nil
}

// LoadCheckIn unpacks the immutable Check-in concierge portraits and attaches
// them to a. All sprites are read-only and shared across sessions.
func (a *Assets) LoadCheckIn(checkInPack []byte) error {
	pack, err := checkinart.LoadEmbedded(checkInPack)
	if err != nil {
		return err
	}
	for _, sz := range checkInSizes {
		if pack.Sprite(sz.N) == nil {
			return fmt.Errorf("checkin pack: missing portrait size %d", sz.N)
		}
	}
	a.CheckIn = pack
	return nil
}

// Validate unpacks every picture and compares it with its checksum. If portrait
// animation overlays are loaded, every shipped scene is decoded and verified
// against its base artwork as well.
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
	if a.SFWPolicy != nil && a.ArtPackSHA256 != "" && a.SFWPolicy.ArtPackSHA256 != a.ArtPackSHA256 {
		failed = errors.Join(failed, fmt.Errorf("sfw policy hash mismatch: got %s want %s", a.ArtPackSHA256, a.SFWPolicy.ArtPackSHA256))
	}
	if a.CheckIn != nil {
		for _, sz := range checkInSizes {
			if a.CheckIn.Sprite(sz.N) == nil {
				failed = errors.Join(failed, fmt.Errorf("checkin pack: missing portrait size %d", sz.N))
			}
		}
	}
	if failed != nil || a.Poses == nil {
		return failed
	}

	type poseJob struct {
		scene *poseanim.Scene
		base  *art.Art
	}
	var jobs []poseJob
	for _, c := range ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			key := artKey(c.ID, stage)
			mode := poseanim.ModePortrait
			if stage == 5 {
				mode = poseanim.ModeFinal
			}
			sc := a.Poses.Scene(key, string(c.Collection), mode)
			if sc == nil {
				failed = errors.Join(failed, fmt.Errorf("pose pack: missing %s (%s, %s)", key, c.Collection, mode))
				continue
			}
			jobs = append(jobs, poseJob{scene: sc, base: a.Art[key]})
		}
	}
	poseErrs := make(chan error)
	poseNext := make(chan poseJob)
	for range runtime.GOMAXPROCS(0) {
		go func() {
			for j := range poseNext {
				_, err := j.scene.Decode(j.base)
				poseErrs <- err
			}
		}()
	}
	go func() {
		for _, j := range jobs {
			poseNext <- j
		}
		close(poseNext)
	}()
	for range jobs {
		failed = errors.Join(failed, <-poseErrs)
	}
	return failed
}
