package ffflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

// CoverOptions says what [PlanCover] is to make.
type CoverOptions struct {
	Batch

	// Image is the picture to show. It is required (DEC-4).
	Image string
}

// PlanCover plans turning MP3 files into 1920×1080 H.264 videos that show one
// image, with the MP3 audio copied. The whole image is shown, with black bars
// where it isn't 16:9. song.mp3 becomes song.mp4. An MP3 with a sample rate
// below 16 kHz fails when the plan runs (DEC-14).
//
// It returns a [*RefusedError] when the request can't be carried out, and
// [ErrFFmpegNotFound] when FFmpeg is missing.
func PlanCover(opts CoverOptions) (*Plan, error) {
	if opts.Image == "" {
		return nil, refuse("no image given")
	}
	if err := checkFile("image", opts.Image); err != nil {
		return nil, err
	}
	image, err := absPath(opts.Image)
	if err != nil {
		return nil, err
	}
	plan, err := newPlan(opts.Batch, format{
		accepts: []string{".mp3"},
		outputName: func(input string) string {
			stem, _ := splitExt(input)
			return stem + ".mp4"
		},
	}, image)
	if err != nil {
		return nil, err
	}
	plan.make = func(ctx context.Context, t tools, input, staged string, progress func(float64)) (string, error) {
		return "", makeCover(ctx, t, image, input, staged, progress)
	}
	return plan, nil
}

// coverFilter turns the image into an endless 25 fps video. The picture is
// composed once, over black so that transparent parts are black too, and the
// finished frame is repeated. HD players expect BT.709 colors.
const coverFilter = "color=c=black:s=1920x1080:r=25:d=0.04,format=gbrp[background];" +
	"[0:v:0]scale=1920:1080:force_original_aspect_ratio=decrease,format=gbrap[image];" +
	"[background][image]overlay=(W-w)/2:(H-h)/2:format=gbrp," +
	"scale=out_color_matrix=bt709:out_range=tv,format=yuv420p,setsar=1," +
	"loop=loop=-1:size=1,setpts=N/25/TB[video]"

func makeCover(ctx context.Context, t tools, image, input, staged string, progress func(float64)) error {
	seconds, err := probeMP3(ctx, t, input)
	if err != nil {
		return err
	}
	// Under its own name, FFmpeg could take the image for a numbered sequence
	// ("c%d.png") or trust a wrong extension. A plain name has it look at the
	// content.
	work := filepath.Dir(staged)
	if err := copyFile(image, filepath.Join(work, "image")); err != nil {
		return fmt.Errorf("can't read the image: %w", err)
	}
	args := []string{
		"-i", fileURL("image"), "-i", fileURL(input),
		"-filter_complex", coverFilter, "-map", "[video]", "-map", "1:a:0",
		"-map_metadata", "1", "-map_chapters", "-1",
		"-c:v", "libx264", "-preset", "veryfast", "-tune", "stillimage", "-r", "25",
		"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709",
		"-c:a", "copy", "-shortest", "-movflags", "+faststart",
		fileURL(filepath.Base(staged)),
	}
	return runFFmpeg(ctx, t, work, args, fractionOf(seconds, progress))
}

// minCoverRate is the lowest sample rate, in Hz, that the MP4 standard allows
// for MP3 audio. FFmpeg can be told to go below it, but macOS then plays no
// sound (DEC-14).
const minCoverRate = 16000

// probeMP3 checks that a file really holds MP3 audio that an MP4 can take, and
// returns its length in seconds, or 0 when it isn't known.
func probeMP3(ctx context.Context, t tools, input string) (float64, error) {
	var info struct {
		Streams []struct {
			Codec      string `json:"codec_name"`
			SampleRate string `json:"sample_rate"`
		}
		Format struct{ Duration string }
	}
	err := probe(ctx, t, input, &info, "-select_streams", "a:0",
		"-show_entries", "stream=codec_name,sample_rate:format=duration")
	if err != nil {
		return 0, err
	}
	if len(info.Streams) == 0 || info.Streams[0].Codec != "mp3" {
		return 0, errors.New("it holds no MP3 audio")
	}
	if rate, err := strconv.Atoi(info.Streams[0].SampleRate); err == nil && rate < minCoverRate {
		return 0, fmt.Errorf("its sample rate is %d Hz, and an MP4 can't hold MP3 audio below %d Hz; convert it to a higher rate first",
			rate, minCoverRate)
	}
	seconds, _ := strconv.ParseFloat(info.Format.Duration, 64)
	return seconds, nil
}

func copyFile(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	target, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, source)
	return errors.Join(err, target.Close())
}
