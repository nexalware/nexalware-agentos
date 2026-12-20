package models

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"time"
)

// What tells speech from broken sound: a voice holds for many moments in a row, a click does not.
const (
	momentsASecond  = 100
	shortestChecked = 1 * momentsASecond
	heldMoments     = 5
	quietShare      = 0.05
	leastHeld       = 0.2
	faultyFor       = 10 * time.Minute
)

// brokenSpeech is the failure for sound without words in it; the model is skipped for a while.
func brokenSpeech(route Route) *Error {
	name := route.Provider.Name()
	e := providerError(CodeBadResponse, name, "provider returned broken speech", 0, nil)
	e.TripsCircuit, e.SkipModelFor = false, faultyFor
	e.Detail = "the sound holds only clicks, not words"
	e.ForDeveloper = fmt.Sprintf("%s returned broken sound (only clicks, no words) from %s, so it is skipped for %.0f minutes; "+
		"name a voice of another provider as well, so speech can go on there", name, route.Model, faultyFor.Minutes())
	e.Message = "I can't speak right now. Please try again in a few minutes."
	return e
}

// onlyClicks reports whether a WAV file of 16-bit samples holds clicks in silence instead of speech. Other formats are not judged.
func onlyClicks(file []byte) bool {
	samples, rate, channels := wavSamples(file)
	step := rate / momentsASecond * channels
	if step <= 0 || len(samples)/2/step < shortestChecked {
		return false
	}
	var loud []float64
	for at := 0; at+step*2 <= len(samples); at += step * 2 {
		sum := 0.0
		for i := at; i < at+step*2; i += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(samples[i:])))
			sum += v * v
		}
		loud = append(loud, math.Sqrt(sum/float64(step)))
	}
	sorted := slices.Sorted(slices.Values(loud))
	quiet := sorted[len(sorted)*98/100] * quietShare
	if quiet == 0 {
		return true
	}
	held, run := 0, 0
	for _, l := range append(loud, 0) {
		if l > quiet {
			run++
			continue
		}
		if run >= heldMoments {
			held += run
		}
		run = 0
	}
	return float64(held) < leastHeld*float64(len(loud))
}

// wavSamples returns a WAV file's 16-bit samples with their rate and channels; nothing for other files.
func wavSamples(file []byte) (samples []byte, rate, channels int) {
	if !isWAV(file) {
		return nil, 0, 0
	}
	for at := 12; at+8 <= len(file); {
		size := int(binary.LittleEndian.Uint32(file[at+4:]))
		body := file[at+8:]
		switch string(file[at : at+4]) {
		case "fmt ":
			if len(body) < 16 || binary.LittleEndian.Uint16(body) != 1 || binary.LittleEndian.Uint16(body[14:]) != 16 {
				return nil, 0, 0
			}
			channels, rate = int(binary.LittleEndian.Uint16(body[2:])), int(binary.LittleEndian.Uint32(body[4:]))
		case "data":
			return body[:min(size, len(body))], rate, channels
		}
		if size < 0 || size > len(body) {
			return nil, 0, 0
		}
		at += 8 + size + size%2
	}
	return nil, 0, 0
}
