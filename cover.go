package ffflow

// CoverOptions says what [PlanCover] is to make.
type CoverOptions struct {
	Batch

	// Image is the picture to show. It is required (DEC-4).
	Image string
}

// PlanCover plans turning MP3 files into 1920×1080 H.264 videos that show one
// image, with the MP3 audio copied. The whole image is shown, with black bars
// where it isn't 16:9. song.mp3 becomes song.mp4.
//
// It returns a [*RefusedError] when the request can't be carried out, and
// [ErrFFmpegNotFound] when FFmpeg is missing.
func PlanCover(opts CoverOptions) (*Plan, error) {
	if err := checkFile("image", opts.Image); err != nil {
		return nil, err
	}
	return newPlan(opts.Batch, format{inputExt: ".mp3", outputExt: ".mp4"}, opts.Image)
}
