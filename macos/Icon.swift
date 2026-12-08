import AppKit
let destination=CommandLine.arguments[1]
try FileManager.default.createDirectory(atPath:destination,withIntermediateDirectories:true)
for (size,scale) in [(16,1),(16,2),(32,1),(32,2),(128,1),(128,2),(256,1),(256,2),(512,1),(512,2)] {
    let pixels=size*scale
    let image=NSImage(size:NSSize(width:pixels,height:pixels))
    image.lockFocus()
    let transform=NSAffineTransform();transform.scale(by:CGFloat(pixels)/1024);transform.concat()
    let bg=NSBezierPath(roundedRect:NSRect(x:30,y:30,width:964,height:964),xRadius:220,yRadius:220)
    NSGradient(starting:NSColor(calibratedRed:0.04,green:0.24,blue:0.25,alpha:1),ending:NSColor(calibratedRed:0.03,green:0.50,blue:0.43,alpha:1))!.draw(in:bg,angle:55)
    let shield=NSBezierPath();shield.move(to:NSPoint(x:512,y:840));shield.line(to:NSPoint(x:780,y:737));shield.line(to:NSPoint(x:754,y:445));shield.curve(to:NSPoint(x:512,y:208),controlPoint1:NSPoint(x:734,y:350),controlPoint2:NSPoint(x:620,y:250));shield.curve(to:NSPoint(x:270,y:445),controlPoint1:NSPoint(x:404,y:250),controlPoint2:NSPoint(x:290,y:350));shield.line(to:NSPoint(x:244,y:737));shield.close()
    NSColor.white.withAlphaComponent(0.95).setStroke();shield.lineWidth=36;shield.lineJoinStyle = .round;shield.stroke()
    let pulse=NSBezierPath();pulse.move(to:NSPoint(x:325,y:530));pulse.line(to:NSPoint(x:418,y:530));pulse.line(to:NSPoint(x:468,y:635));pulse.line(to:NSPoint(x:548,y:410));pulse.line(to:NSPoint(x:603,y:530));pulse.line(to:NSPoint(x:700,y:530));pulse.lineWidth=36;pulse.lineCapStyle = .round;pulse.lineJoinStyle = .round
    NSColor(calibratedRed:0.50,green:0.96,blue:0.73,alpha:1).setStroke();pulse.stroke()
    image.unlockFocus()
    let rep=NSBitmapImageRep(data:image.tiffRepresentation!)!
    let name="icon_\(size)x\(size)\(scale==2 ? "@2x" : "").png"
    try rep.representation(using:.png,properties:[:])!.write(to:URL(fileURLWithPath:destination).appendingPathComponent(name))
}
