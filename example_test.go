package ffflow_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/johnfoland/ffflow"
)

// Turn a folder of MP3 files into videos, printing progress.
func Example() {
	plan, err := ffflow.PlanCover(ffflow.CoverOptions{
		Image: "art.png",
		Batch: ffflow.Batch{Inputs: []string{"album"}, OutputDir: "videos"},
	})
	if err != nil {
		log.Fatal(err)
	}
	results, err := plan.Run(context.Background(), func(p ffflow.Progress) {
		fmt.Printf("%d/%d %s %.0f%%\n", p.Index+1, p.Total, p.Input, 100*p.Fraction)
	})
	for _, r := range results {
		fmt.Println(r.Input, r.Status)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// A mistake in the request is reported before anything is written.
func ExamplePlanCover() {
	_, err := ffflow.PlanCover(ffflow.CoverOptions{
		Batch: ffflow.Batch{Inputs: []string{"song.mp3"}},
	})
	var refused *ffflow.RefusedError
	fmt.Println(errors.As(err, &refused), err)
	// Output: true no image given
}

// Repeat videos up to ten minutes, and say what was left out of them.
func ExamplePlanExtend() {
	plan, err := ffflow.PlanExtend(ffflow.ExtendOptions{
		Duration: 10 * time.Minute,
		Batch:    ffflow.Batch{Inputs: []string{"loops"}},
	})
	if err != nil {
		log.Fatal(err)
	}
	results, err := plan.Run(context.Background(), nil)
	for _, r := range results {
		fmt.Println(r.Output, r.Status, r.Note)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// Make videos that play forwards and then backwards.
func ExamplePlanYoyo() {
	plan, err := ffflow.PlanYoyo(ffflow.YoyoOptions{
		Batch: ffflow.Batch{Inputs: []string{"clip.mov", "loops"}},
	})
	if err != nil {
		log.Fatal(err)
	}
	results, err := plan.Run(context.Background(), nil)
	for _, r := range results {
		fmt.Println(r.Output, r.Status)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// Remove the audio from videos, and say what else is missing from them.
func ExamplePlanMute() {
	plan, err := ffflow.PlanMute(ffflow.MuteOptions{
		Batch: ffflow.Batch{Inputs: []string{"clip.mp4", "loops"}},
	})
	if err != nil {
		log.Fatal(err)
	}
	results, err := plan.Run(context.Background(), nil)
	for _, r := range results {
		fmt.Println(r.Output, r.Status, r.Note)
	}
	if err != nil {
		log.Fatal(err)
	}
}
