// ocr <lang> <image>... prints a JSON array of PageLines: every line of
// text Vision recognises, boxed in pixels with the origin at the top left.
import Foundation
import ImageIO
import Vision

struct Line: Encodable {
  let x, y, w, h: Double
  let text: String
  enum CodingKeys: String, CodingKey { case x = "X", y = "Y", w = "W", h = "H", text = "Text" }
}

struct PageLines: Encodable {
  let page: String
  let width, height: Int
  let lines: [Line]
  enum CodingKeys: String, CodingKey { case page = "Page", width = "Width", height = "Height", lines = "Lines" }
}

func fail(_ message: String) -> Never {
  FileHandle.standardError.write(Data((message + "\n").utf8))
  exit(1)
}

let args = Array(CommandLine.arguments.dropFirst())
guard args.count >= 1 else { fail("usage: ocr <lang> <image>...") }
let lang = args[0]

var pages: [PageLines] = []
for path in args.dropFirst() {
  // ImageIO gives the image at its pixel size; NSImage would scale by DPI.
  guard let source = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil),
    let image = CGImageSourceCreateImageAtIndex(source, 0, nil)
  else { fail("\(path): not a readable image") }
  let request = VNRecognizeTextRequest()
  request.recognitionLevel = .accurate
  request.recognitionLanguages = [lang]
  request.usesLanguageCorrection = true
  do {
    try VNImageRequestHandler(cgImage: image, options: [:]).perform([request])
  } catch {
    fail("\(path): \(error.localizedDescription)")
  }
  let W = Double(image.width), H = Double(image.height)
  var lines: [Line] = []
  for observation in request.results ?? [] {
    guard let text = observation.topCandidates(1).first?.string else { continue }
    // Vision boxes are normalised with the origin at the bottom left.
    let b = observation.boundingBox
    lines.append(Line(x: b.minX * W, y: (1 - b.maxY) * H, w: b.width * W, h: b.height * H, text: text))
  }
  pages.append(PageLines(page: (path as NSString).lastPathComponent, width: image.width, height: image.height, lines: lines))
}

do {
  FileHandle.standardOutput.write(try JSONEncoder().encode(pages))
} catch {
  fail("encode: \(error)")
}
