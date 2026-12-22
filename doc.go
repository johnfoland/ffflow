// Package ffflow runs specific FFmpeg workflows on batches of files.
//
// There are three: [PlanCover] turns MP3 files into videos that show an image,
// [PlanExtend] repeats videos without re-encoding them, and [PlanYoyo] plays
// videos forwards and then backwards. Each checks what is asked for and returns
// a [Plan], which writes nothing until [Plan.Run].
//
// It is the library behind the ffflow command, and needs ffmpeg and ffprobe,
// version 5.1 or later, on PATH.
package ffflow
