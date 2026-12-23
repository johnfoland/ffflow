// Checks that macOS's own player framework, AVFoundation, gets sound from media
// files. FFprobe reading a file says nothing about that.
//
//     swift tools/review/avaudio.swift video.mp4 [more files]
//
// For each file it prints the tracks AVFoundation lists and the peak level of
// the first audio track, decoded in full. It exits with 1 when a file has no
// audio track, can't be decoded or is silent.
//
// It doesn't play the file, compare the sound with the source, look at the
// picture or any further audio track, or say anything about other players.

import AVFoundation

struct Failure: Error, CustomStringConvertible {
    let description: String
}

/// Decodes a track to 16-bit samples and returns the highest level in it.
func peak(of track: AVAssetTrack, in asset: AVAsset) throws -> Int {
    let reader = try AVAssetReader(asset: asset)
    let output = AVAssetReaderTrackOutput(track: track, outputSettings: [
        AVFormatIDKey: kAudioFormatLinearPCM,
        AVLinearPCMBitDepthKey: 16,
        AVLinearPCMIsFloatKey: false,
        AVLinearPCMIsBigEndianKey: false,
        AVLinearPCMIsNonInterleaved: false,
    ])
    reader.add(output)
    guard reader.startReading() else {
        throw Failure(description: "can't decode: \(String(describing: reader.error))")
    }
    var highest = 0
    while let buffer = output.copyNextSampleBuffer() {
        guard let block = CMSampleBufferGetDataBuffer(buffer) else { continue }
        var samples = [Int16](repeating: 0, count: CMBlockBufferGetDataLength(block) / 2)
        let status = samples.withUnsafeMutableBytes {
            CMBlockBufferCopyDataBytes(block, atOffset: 0, dataLength: $0.count, destination: $0.baseAddress!)
        }
        guard status == noErr else { throw Failure(description: "can't read samples: \(status)") }
        highest = samples.reduce(highest) { max($0, abs(Int($1))) }
    }
    guard reader.status == .completed else {
        throw Failure(description: "decoding stopped: \(String(describing: reader.error))")
    }
    return highest
}

let paths = CommandLine.arguments.dropFirst()
if paths.isEmpty {
    print("usage: swift tools/review/avaudio.swift FILE...")
    exit(2)
}
var failed = false
for path in paths {
    do {
        let asset = AVURLAsset(url: URL(fileURLWithPath: path))
        let tracks = try await asset.load(.tracks)
        let kinds = tracks.map(\.mediaType.rawValue).joined(separator: ", ")
        guard let audio = tracks.first(where: { $0.mediaType == .audio }) else {
            throw Failure(description: "no audio track; tracks: \(kinds)")
        }
        let level = try peak(of: audio, in: asset)
        guard level > 0 else { throw Failure(description: "silent; tracks: \(kinds)") }
        print("\(path): sound, peak \(level) of 32768; tracks: \(kinds)")
    } catch {
        print("\(path): FAILED: \(error)")
        failed = true
    }
}
exit(failed ? 1 : 0)
