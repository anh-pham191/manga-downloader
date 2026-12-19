// render letter <src> <dst> <bubbles.json>
//   Erases each bubble and letters its text; prints a JSON array of Fit.
// render sheet <dst> <page>...
//   Draws a contact sheet: 4 pages a row, each 360 px wide (at most 1,080 px
//   tall), name under each.
// The output format follows dst's extension: .jpg/.jpeg or .png.
import AppKit
import ImageIO

// Lettering values. They were tuned by eye on a real chapter; this file
// is their only home.
let erasePad = 5.0
let eraseRadius = 6.0
let ringWidth = 3
let whiteAbove = 0.6  // a ring median above this is filled pure white
let lightTextBelow = 0.5  // a fill below this gets white text
let accentRoomX = 2.0
let accentRoomY = 0.06  // share of the height, top and bottom, for stacked accents
let maxSize = 26.0
let minSize = 7.0
let sizeStep = 0.5
let lineHeightMultiple = 0.92
let jpegQuality = 0.92

let sheetColumns = 4
let sheetCellWidth = 360.0
let sheetGap = 12.0
let sheetLabelHeight = 22.0
let sheetMaxAspect = 3.0  // a cell is at most this many times as tall as wide

struct LetterBubble: Decodable {
  let id: String
  let box: [Double]
  let lineHeight: Double
  let text: String
  enum CodingKeys: String, CodingKey { case id = "ID", box = "Box", lineHeight = "LineHeight", text = "Text" }
}

struct Fit: Encodable {
  let id: String
  let size: Double
  let fit: Bool
  enum CodingKeys: String, CodingKey { case id = "ID", size = "Size", fit = "Fit" }
}

func fail(_ message: String) -> Never {
  FileHandle.standardError.write(Data((message + "\n").utf8))
  exit(1)
}

func loadImage(_ path: String) -> CGImage {
  guard let source = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil),
    let image = CGImageSourceCreateImageAtIndex(source, 0, nil)
  else { fail("\(path): not a readable image") }
  return image
}

// canvas returns an RGBA bitmap; every source is redrawn into one so that
// grey, paletted and CMYK pages all sample and encode the same way.
func canvas(_ width: Int, _ height: Int) -> NSBitmapImageRep {
  guard
    let rep = NSBitmapImageRep(
      bitmapDataPlanes: nil, pixelsWide: width, pixelsHigh: height, bitsPerSample: 8,
      samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
      bytesPerRow: 0, bitsPerPixel: 0)
  else { fail("cannot allocate a \(width)x\(height) canvas") }
  return rep
}

// copyOf draws image onto white, so transparent pixels sample and
// letter as the white paper they stand for, not as black.
func copyOf(_ image: CGImage) -> NSBitmapImageRep {
  let rep = canvas(image.width, image.height)
  let cg = NSGraphicsContext(bitmapImageRep: rep)!.cgContext
  let all = CGRect(x: 0, y: 0, width: image.width, height: image.height)
  cg.setFillColor(CGColor(gray: 1, alpha: 1))
  cg.fill(all)
  cg.draw(image, in: all)
  return rep
}

// drawFlipped runs body with AppKit drawing in pixels, origin top left,
// matching the boxes OCR reports.
func drawFlipped(_ rep: NSBitmapImageRep, _ body: () -> Void) {
  let cg = NSGraphicsContext(bitmapImageRep: rep)!.cgContext
  cg.saveGState()
  cg.translateBy(x: 0, y: CGFloat(rep.pixelsHigh))
  cg.scaleBy(x: 1, y: -1)
  NSGraphicsContext.saveGraphicsState()
  NSGraphicsContext.current = NSGraphicsContext(cgContext: cg, flipped: true)
  body()
  NSGraphicsContext.restoreGraphicsState()
  cg.restoreGState()
}

// encoderFor checks dst's extension before any drawing, so a bad name
// fails fast.
func encoderFor(_ dst: String) -> (NSBitmapImageRep.FileType, [NSBitmapImageRep.PropertyKey: Any]) {
  switch (dst as NSString).pathExtension.lowercased() {
  case "jpg", "jpeg": return (.jpeg, [.compressionFactor: jpegQuality])
  case "png": return (.png, [:])
  default: fail("\(dst): output must end in .jpg, .jpeg or .png")
  }
}

// write replaces dst atomically, so a reader never sees half a page.
func write(_ rep: NSBitmapImageRep, to dst: String) {
  let (type, props) = encoderFor(dst)
  guard let data = rep.representation(using: type, properties: props) else { fail("\(dst): cannot encode") }
  do {
    try data.write(to: URL(fileURLWithPath: dst), options: .atomic)
  } catch {
    fail("\(dst): \(error.localizedDescription)")
  }
}

// ringMedian is the median grey of a ring just outside r, read from the
// untouched page so neighbouring bubbles don't colour each other.
func ringMedian(_ page: NSBitmapImageRep, _ r: CGRect) -> Double {
  var greys: [Double] = []
  func sample(_ x: Double, _ y: Double) {
    if let c = page.colorAt(x: Int(x), y: Int(y))?.usingColorSpace(.deviceGray) {
      greys.append(c.whiteComponent)
    }
  }
  for t in 1...ringWidth {
    let o = Double(t)
    for x in stride(from: r.minX - o, through: r.maxX + o, by: 2) {
      sample(x, r.minY - o)
      sample(x, r.maxY + o)
    }
    for y in stride(from: r.minY - o, through: r.maxY + o, by: 2) {
      sample(r.minX - o, y)
      sample(r.maxX + o, y)
    }
  }
  greys.sort()
  return greys.isEmpty ? 1 : greys[greys.count / 2]
}

func letterOne(_ b: LetterBubble, page: NSBitmapImageRep) -> Fit {
  guard b.box.count == 4 else { fail("bubble \(b.id): box needs 4 numbers") }
  var r = CGRect(
    x: b.box[0] - erasePad, y: b.box[1] - erasePad,
    width: b.box[2] + 2 * erasePad, height: b.box[3] + 2 * erasePad)
  let median = ringMedian(page, r)
  let grey = median > whiteAbove ? 1 : median
  let fill = NSColor(deviceWhite: grey, alpha: 1)
  let ink = grey < lightTextBelow ? NSColor.white : NSColor.black
  fill.setFill()
  NSBezierPath(roundedRect: r, xRadius: eraseRadius, yRadius: eraseRadius).fill()

  r = r.insetBy(dx: -accentRoomX, dy: -r.height * accentRoomY)
  // Lowercase marks a handwritten note; speech is lettered in capitals.
  let handwritten = b.text.rangeOfCharacter(from: .lowercaseLetters) != nil
  let fontName = handwritten ? "ChalkboardSE-Regular" : "ChalkboardSE-Bold"
  let para = NSMutableParagraphStyle()
  para.alignment = .center
  para.lineHeightMultiple = lineHeightMultiple
  para.lineBreakMode = .byWordWrapping

  var size = max(min(b.lineHeight * 1.05, maxSize), minSize)
  var attrs: [NSAttributedString.Key: Any] = [:]
  var height = 0.0
  var fits = false
  while true {
    guard let font = NSFont(name: fontName, size: size) else { fail("font \(fontName) is missing") }
    attrs = [.font: font, .paragraphStyle: para, .foregroundColor: ink]
    height = (b.text as NSString).boundingRect(
      with: CGSize(width: r.width, height: 10000), options: [.usesLineFragmentOrigin], attributes: attrs
    ).height
    let widest =
      b.text.split(separator: " ").map { (String($0) as NSString).size(withAttributes: attrs).width }.max() ?? 0
    fits = height <= r.height && widest <= r.width
    if fits || size <= minSize { break }
    size = max(size - sizeStep, minSize)
  }
  // Text that overflows the erased box would sit on the art; fill behind
  // the area actually drawn as well.
  let textRect = CGRect(x: r.minX, y: r.midY - height / 2, width: r.width, height: height)
  fill.setFill()
  NSBezierPath(roundedRect: textRect.insetBy(dx: -2, dy: -2), xRadius: eraseRadius, yRadius: eraseRadius).fill()
  (b.text as NSString).draw(with: textRect, options: [.usesLineFragmentOrigin], attributes: attrs)
  return Fit(id: b.id, size: size, fit: fits)
}

func letter(src: String, dst: String, bubblesPath: String) {
  _ = encoderFor(dst)
  let bubbles: [LetterBubble]
  do {
    bubbles = try JSONDecoder().decode([LetterBubble].self, from: Data(contentsOf: URL(fileURLWithPath: bubblesPath)))
  } catch {
    fail("\(bubblesPath): \(error)")
  }
  let image = loadImage(src)
  let page = copyOf(image)
  let out = copyOf(image)
  var report: [Fit] = []
  drawFlipped(out) {
    for b in bubbles { report.append(letterOne(b, page: page)) }
  }
  write(out, to: dst)
  do {
    FileHandle.standardOutput.write(try JSONEncoder().encode(report))
  } catch {
    fail("encode: \(error)")
  }
}

func sheet(dst: String, pages: [String]) {
  _ = encoderFor(dst)
  guard !pages.isEmpty else { fail("sheet: no pages") }
  let images = pages.map(loadImage)
  // A very tall page is shrunk to fit the cell's height cap, so one long
  // strip cannot push the sheet past JPEG's 65,535 px limit.
  let maxHeight = sheetCellWidth * sheetMaxAspect
  let scaled = images.map { min(sheetCellWidth * Double($0.height) / Double($0.width), maxHeight) }
  let cellWidths = images.enumerated().map { i, image in
    min(sheetCellWidth, scaled[i] * Double(image.width) / Double(image.height))
  }
  var rowHeights: [Double] = []
  for start in stride(from: 0, to: images.count, by: sheetColumns) {
    rowHeights.append(scaled[start..<min(start + sheetColumns, images.count)].max()! + sheetLabelHeight)
  }
  let columns = min(sheetColumns, images.count)
  let width = Int(Double(columns) * sheetCellWidth + Double(columns + 1) * sheetGap)
  let height = Int(rowHeights.reduce(0, +) + Double(rowHeights.count + 1) * sheetGap)
  let out = canvas(width, height)
  let label: [NSAttributedString.Key: Any] = [
    .font: NSFont.systemFont(ofSize: 14), .foregroundColor: NSColor.black,
  ]
  drawFlipped(out) {
    NSColor.white.setFill()
    NSRect(x: 0, y: 0, width: width, height: height).fill()
    var y = sheetGap
    for (row, rowHeight) in rowHeights.enumerated() {
      for column in 0..<sheetColumns {
        let i = row * sheetColumns + column
        guard i < images.count else { break }
        let x = sheetGap + Double(column) * (sheetCellWidth + sheetGap)
        let rect = NSRect(
          x: x + (sheetCellWidth - cellWidths[i]) / 2, y: y, width: cellWidths[i], height: scaled[i])
        // Drawn over the white fill, so transparent pixels show white.
        NSImage(cgImage: images[i], size: .zero).draw(
          in: rect, from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
        let name = (pages[i] as NSString).lastPathComponent as NSString
        name.draw(at: NSPoint(x: x, y: y + scaled[i] + 3), withAttributes: label)
      }
      y += rowHeight + sheetGap
    }
  }
  write(out, to: dst)
}

let args = Array(CommandLine.arguments.dropFirst())
switch args.first {
case "letter" where args.count == 4:
  letter(src: args[1], dst: args[2], bubblesPath: args[3])
case "sheet" where args.count >= 3:
  sheet(dst: args[1], pages: Array(args.dropFirst(2)))
default:
  fail("usage: render letter <src> <dst> <bubbles.json> | render sheet <dst> <page>...")
}
