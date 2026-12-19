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
// Each drawn line gets its own backing fill, hugging its glyphs: a fill
// sized from the whole text area covered art beside small labels and signs
// whenever the text wrapped narrower than the area.
let backingPadX = 2.0  // px each side of a line's glyphs
let backingPadY = 1.0  // px above and below a line's glyphs
let backingRadius = 3.0
let blankWithin = 0.08  // a line whose pixels are all this close to the fill is left unfilled

// Balloon finding: on a white fill, the light area around the recognised
// lines is filled so lines OCR missed in the same balloon go too.
let seedPad = 2.0  // px around the box to seed the fill: reaches past glyphs that hug it, but not across a tight outline
let lightAbove = 0.80  // a grey at or above this is balloon interior; glyph edges fall below it
// OCR that reads part of a balloon misses a few lines of it at most, so the
// balloon lies within a few line heights of the box; a fill that reaches
// further has leaked through a gap in the outline into the panel.
let balloonReachX = 4.0  // line heights a balloon may extend left and right of the box
let balloonReachY = 4.0  // line heights a balloon may extend above and below the box
// An enclosed dark shape is erased only when it is lettering-sized: a letter
// or a short word. Frame lines, hair and heads joined to a balloon are larger.
let letterMaxHeight = 1.6  // line heights
let letterMaxWidth = 6.0  // line heights
let balloonGrowth = 0.5  // inside a balloon the text area may grow this share of the padded box each side
let balloonTextMargin = 6.0  // px between the text area and the balloon edge, so text and its backing fill clear the outline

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

// Balloon is the interior found around a bubble's lines, in page pixels
// over minX...maxX, minY...maxY: inside marks the light interior and the
// lettering-sized shapes it encloses.
struct Balloon {
  let minX: Int, minY: Int, maxX: Int, maxY: Int
  let inside: [Bool]

  func contains(_ x: Int, _ y: Int) -> Bool {
    x >= minX && x <= maxX && y >= minY && y <= maxY && inside[(y - minY) * (maxX - minX + 1) + (x - minX)]
  }

  // near is inside, dilated by a pixel, so the anti-aliased edges of the
  // glyphs go with them.
  func near(_ x: Int, _ y: Int) -> Bool {
    for dy in -1...1 {
      for dx in -1...1 where contains(x + dx, y + dy) { return true }
    }
    return false
  }
}

// Flood holds the untouched page's light map and the scratch space every
// fill reuses: a fill stamps the pixels it reaches, so no page-sized array
// is cleared per bubble. Fills are iterative; a balloon can be large.
final class Flood {
  let width: Int, height: Int
  let light: [Bool]
  var mark: [UInt32]
  var stamp: UInt32 = 0
  var stack: [Int] = []

  init(_ page: NSBitmapImageRep) {
    width = page.pixelsWide
    height = page.pixelsHigh
    let row = page.bytesPerRow, step = page.samplesPerPixel
    let data = page.bitmapData!
    let threshold = lightAbove * 255
    var light = [Bool](repeating: false, count: width * height)
    for y in 0..<height {
      for x in 0..<width {
        let p = data + y * row + x * step
        light[y * width + x] = 0.299 * Double(p[0]) + 0.587 * Double(p[1]) + 0.114 * Double(p[2]) >= threshold
      }
    }
    self.light = light
    mark = [UInt32](repeating: 0, count: width * height)
  }

  // balloon fills the light pixels 4-connected to those inside seeds. It
  // gives up, returning nil, when the fill touches the page border or
  // leaves bound: the text then sits on open art or in a balloon open to
  // the panel, not in a closed balloon.
  func balloon(seeds: CGRect, bound: CGRect, lineHeight: Double) -> Balloon? {
    let x0 = max(Int(seeds.minX.rounded(.down)), 0), x1 = min(Int(seeds.maxX.rounded(.up)), width) - 1
    let y0 = max(Int(seeds.minY.rounded(.down)), 0), y1 = min(Int(seeds.maxY.rounded(.up)), height) - 1
    guard x0 <= x1, y0 <= y1 else { return nil }
    let bx0 = Int(bound.minX.rounded(.down)), bx1 = Int(bound.maxX.rounded(.up)) - 1
    let by0 = Int(bound.minY.rounded(.down)), by1 = Int(bound.maxY.rounded(.up)) - 1

    stamp += 1
    let region = stamp
    stack.removeAll(keepingCapacity: true)
    for y in y0...y1 {
      for x in x0...x1 {
        let i = y * width + x
        if light[i] && mark[i] != region {
          mark[i] = region
          stack.append(i)
        }
      }
    }
    if stack.isEmpty { return nil }
    var minX = width, minY = height, maxX = -1, maxY = -1
    while let i = stack.popLast() {
      let x = i % width, y = i / width
      if x == 0 || y == 0 || x == width - 1 || y == height - 1 { return nil }
      if x < bx0 || x > bx1 || y < by0 || y > by1 { return nil }
      minX = min(minX, x)
      maxX = max(maxX, x)
      minY = min(minY, y)
      maxY = max(maxY, y)
      for n in [i - 1, i + 1, i - width, i + width] where light[n] && mark[n] != region {
        mark[n] = region
        stack.append(n)
      }
    }

    // Holes: fill what is not region from the border of the box one pixel
    // outside the region's; whatever that fill cannot reach is enclosed.
    // The region never touches the page border, so that box is on the page.
    let ex0 = minX - 1, ex1 = maxX + 1, ey0 = minY - 1, ey1 = maxY + 1
    stamp += 1
    let outside = stamp
    stack.removeAll(keepingCapacity: true)
    func reach(_ x: Int, _ y: Int) {
      let i = y * width + x
      if mark[i] != region && mark[i] != outside {
        mark[i] = outside
        stack.append(i)
      }
    }
    for x in ex0...ex1 {
      reach(x, ey0)
      reach(x, ey1)
    }
    for y in ey0...ey1 {
      reach(ex0, y)
      reach(ex1, y)
    }
    while let i = stack.popLast() {
      let x = i % width, y = i / width
      if x > ex0 { reach(x - 1, y) }
      if x < ex1 { reach(x + 1, y) }
      if y > ey0 { reach(x, y - 1) }
      if y < ey1 { reach(x, y + 1) }
    }

    // Each hole is labelled into 8-connected shapes; only lettering-sized
    // ones join the region.
    let bw = maxX - minX + 1
    var inside = [Bool](repeating: false, count: bw * (maxY - minY + 1))
    stamp += 1
    let labelled = stamp
    var shape: [Int] = []
    for y in minY...maxY {
      for x in minX...maxX {
        let start = y * width + x
        if mark[start] == region {
          inside[(y - minY) * bw + (x - minX)] = true
          continue
        }
        if mark[start] == outside || mark[start] == labelled { continue }
        mark[start] = labelled
        stack.removeAll(keepingCapacity: true)
        stack.append(start)
        shape.removeAll(keepingCapacity: true)
        var sx0 = x, sx1 = x, sy0 = y, sy1 = y
        while let i = stack.popLast() {
          shape.append(i)
          let px = i % width, py = i / width
          sx0 = min(sx0, px)
          sx1 = max(sx1, px)
          sy0 = min(sy0, py)
          sy1 = max(sy1, py)
          // A hole never touches the box around the region, so its
          // neighbours stay within minX-1...maxX+1, minY-1...maxY+1.
          for dy in -1...1 {
            for dx in -1...1 {
              let n = i + dy * width + dx
              if mark[n] != region && mark[n] != outside && mark[n] != labelled {
                mark[n] = labelled
                stack.append(n)
              }
            }
          }
        }
        let lettering =
          Double(sy1 - sy0 + 1) <= letterMaxHeight * lineHeight && Double(sx1 - sx0 + 1) <= letterMaxWidth * lineHeight
        if lettering {
          for i in shape { inside[(i / width - minY) * bw + (i % width - minX)] = true }
        }
      }
    }
    return Balloon(minX: minX, minY: minY, maxX: maxX, maxY: maxY, inside: inside)
  }
}

// paintBalloon fills the balloon, dilated a pixel but never past its
// bounding box, one row run at a time.
func paintBalloon(_ b: Balloon) {
  NSColor.white.setFill()
  for y in b.minY...b.maxY {
    var start = -1
    for x in b.minX...(b.maxX + 1) {
      let on = x <= b.maxX && b.near(x, y)
      if on && start < 0 {
        start = x
      } else if !on && start >= 0 {
        NSRect(x: start, y: y, width: x - start, height: 1).fill()
        start = -1
      }
    }
  }
}

// balloonTextArea grows a rect from box, both sides of an axis at once so
// it stays centred on box, while its new edges stay inside the balloon,
// up to balloonGrowth of padded each side; then keeps balloonTextMargin.
func balloonTextArea(_ b: Balloon, box: CGRect, padded: CGRect) -> CGRect {
  let cx = box.midX, cy = box.midY
  var halfW = box.width / 2, halfH = box.height / 2
  let capW = padded.width * (0.5 + balloonGrowth), capH = padded.height * (0.5 + balloonGrowth)
  func column(_ x: Int) -> Bool {
    for y in Int((cy - halfH).rounded(.down))..<Int((cy + halfH).rounded(.up)) where !b.contains(x, y) { return false }
    return true
  }
  func row(_ y: Int) -> Bool {
    for x in Int((cx - halfW).rounded(.down))..<Int((cx + halfW).rounded(.up)) where !b.contains(x, y) { return false }
    return true
  }
  var growX = true, growY = true
  while growX || growY {
    if growX {
      let n = halfW + 1
      if n > capW || !column(Int((cx - n).rounded(.down))) || !column(Int((cx + n).rounded(.up)) - 1) {
        growX = false
      } else {
        halfW = n
      }
    }
    if growY {
      let n = halfH + 1
      if n > capH || !row(Int((cy - n).rounded(.down))) || !row(Int((cy + n).rounded(.up)) - 1) {
        growY = false
      } else {
        halfH = n
      }
    }
  }
  return CGRect(x: cx - halfW, y: cy - halfH, width: 2 * halfW, height: 2 * halfH)
    .insetBy(dx: balloonTextMargin, dy: balloonTextMargin)
}

// Erased is what erasing a bubble leaves for lettering it.
struct Erased {
  let grey: Double
  let fill: NSColor
  let ink: NSColor
  let area: CGRect
}

func erase(_ b: LetterBubble, page: NSBitmapImageRep, flood: Flood) -> Erased {
  guard b.box.count == 4 else { fail("bubble \(b.id): box needs 4 numbers") }
  let box = CGRect(x: b.box[0], y: b.box[1], width: b.box[2], height: b.box[3])
  let padded = box.insetBy(dx: -erasePad, dy: -erasePad)
  let median = ringMedian(page, padded)
  let grey = median > whiteAbove ? 1 : median
  let fill = NSColor(deviceWhite: grey, alpha: 1)
  let ink = grey < lightTextBelow ? NSColor.white : NSColor.black

  // Only a white fill is searched for a balloon: on a toned or dark fill
  // the light pixels are lettering, not a balloon's interior. Seeds come
  // from just around the box, not the padded box, whose corners can cross
  // the outline of a tight balloon and leak into the page around it.
  var balloon: Balloon? = nil
  let lineHeight = b.lineHeight > 0 ? b.lineHeight : box.height
  let bound = box.insetBy(dx: -balloonReachX * lineHeight, dy: -balloonReachY * lineHeight)
  if grey == 1 {
    balloon = flood.balloon(
      seeds: box.insetBy(dx: -seedPad, dy: -seedPad), bound: bound, lineHeight: lineHeight)
  }
  if let found = balloon { paintBalloon(found) }
  fill.setFill()
  NSBezierPath(roundedRect: padded, xRadius: eraseRadius, yRadius: eraseRadius).fill()

  var area = padded.insetBy(dx: -accentRoomX, dy: -padded.height * accentRoomY)
  if let found = balloon {
    // Both rects are centred on the box, so the larger of each side covers both.
    let roomy = balloonTextArea(found, box: box, padded: padded)
    let w = max(area.width, roomy.width), h = max(area.height, roomy.height)
    area = CGRect(x: box.midX - w / 2, y: box.midY - h / 2, width: w, height: h)
  }
  return Erased(grey: grey, fill: fill, ink: ink, area: area)
}

// lineRects lays text out as NSString drawing does in a box width wide at
// origin, and returns one rect per line: its used part, grown to every
// glyph's ink so stacked accents above a capital are inside it.
func lineRects(_ text: String, attrs: [NSAttributedString.Key: Any], width: Double, origin: CGPoint) -> [CGRect] {
  let storage = NSTextStorage(string: text, attributes: attrs)
  let layout = NSLayoutManager()
  let container = NSTextContainer(size: CGSize(width: width, height: 10000))
  container.lineFragmentPadding = 0
  layout.addTextContainer(container)
  storage.addLayoutManager(layout)
  let font = attrs[.font] as! NSFont
  var rects: [CGRect] = []
  layout.enumerateLineFragments(forGlyphRange: layout.glyphRange(for: container)) { frag, used, _, glyphs, _ in
    var r = used
    for i in glyphs.location..<NSMaxRange(glyphs) {
      let ink = font.boundingRect(forCGGlyph: layout.cgGlyph(at: i))
      if ink.isEmpty { continue }
      let at = layout.location(forGlyphAt: i)
      r = r.union(
        CGRect(x: frag.minX + at.x + ink.minX, y: frag.minY + at.y - ink.maxY, width: ink.width, height: ink.height))
    }
    rects.append(r.offsetBy(dx: origin.x, dy: origin.y))
  }
  return rects
}

// isBlank reports whether every pixel of out under r is within blankWithin
// of grey, so a backing fill there would change nothing.
func isBlank(_ out: NSBitmapImageRep, _ r: CGRect, grey: Double) -> Bool {
  NSGraphicsContext.current?.flushGraphics()
  let x0 = max(Int(r.minX.rounded(.down)), 0), x1 = min(Int(r.maxX.rounded(.up)), out.pixelsWide) - 1
  let y0 = max(Int(r.minY.rounded(.down)), 0), y1 = min(Int(r.maxY.rounded(.up)), out.pixelsHigh) - 1
  guard x0 <= x1, y0 <= y1 else { return true }
  let row = out.bytesPerRow, step = out.samplesPerPixel
  let data = out.bitmapData!
  let target = grey * 255, within = blankWithin * 255
  for y in y0...y1 {
    for x in x0...x1 {
      let p = data + y * row + x * step
      let lum = 0.299 * Double(p[0]) + 0.587 * Double(p[1]) + 0.114 * Double(p[2])
      if abs(lum - target) > within { return false }
    }
  }
  return true
}

func letterOne(_ b: LetterBubble, _ e: Erased, out: NSBitmapImageRep) -> Fit {
  let r = e.area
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
    attrs = [.font: font, .paragraphStyle: para, .foregroundColor: e.ink]
    height = (b.text as NSString).boundingRect(
      with: CGSize(width: r.width, height: 10000), options: [.usesLineFragmentOrigin], attributes: attrs
    ).height
    let widest =
      b.text.split(separator: " ").map { (String($0) as NSString).size(withAttributes: attrs).width }.max() ?? 0
    fits = height <= r.height && widest <= r.width
    if fits || size <= minSize { break }
    size = max(size - sizeStep, minSize)
  }
  // Text that overflows the erased box would sit on the art; each drawn
  // line is backed by the fill as well, where the page under it is not
  // already blank.
  let textRect = CGRect(x: r.minX, y: r.midY - height / 2, width: r.width, height: height)
  e.fill.setFill()
  for line in lineRects(b.text, attrs: attrs, width: r.width, origin: textRect.origin) {
    let backing = line.insetBy(dx: -backingPadX, dy: -backingPadY)
    if isBlank(out, backing, grey: e.grey) { continue }
    NSBezierPath(roundedRect: backing, xRadius: backingRadius, yRadius: backingRadius).fill()
  }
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
  let flood = Flood(page)
  var report: [Fit] = []
  // Every bubble is erased before any is lettered: a balloon shared by two
  // bubbles must not wipe the text of the one lettered first.
  drawFlipped(out) {
    let erased = bubbles.map { erase($0, page: page, flood: flood) }
    for (b, e) in zip(bubbles, erased) { report.append(letterOne(b, e, out: out)) }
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
