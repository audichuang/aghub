// Drives one app through the macOS Accessibility API, for scripts/macos-e2e.
// Keys and clicks go only while that app is frontmost, so nothing reaches
// another application. Build: swiftc -O scripts/axdrive.swift -o axdrive
//
//   axdrive trusted                       exit 0 when this process may use AX
//   axdrive dump <pid>                    the accessibility tree, one node a line
//   axdrive panel <pid>                   dump without the files an open panel lists
//   axdrive menubar <pid>                 the menu bar with its key equivalents
//   axdrive press|focus <pid> <role> <name> [nth]
//   axdrive action <pid> <AXAction> <role> <name> [nth]
//   axdrive set <pid> <role> <name> <value> [nth]
//   axdrive menu <pid> <menu> <item>
//   axdrive key <pid> <chord>             as cmd+w, shift+tab, return, esc
//   axdrive type <pid> <text>             one key event per character
//   axdrive click <pid> <x> <y> [right]   screen points
//   axdrive drag <pid> <x> <y> <x2> <y2>
//   axdrive window <pid>                  "id x y w h" of each window on screen
//   axdrive resize <pid> <w> <h>
//   axdrive attr <pid> <name> [value]     a window attribute, as AXFullScreen true
//   axdrive focused <pid>                 the element the keyboard is on
//   axdrive layers <owner>                on-screen windows of processes named so
//   axdrive inputsource [id]              print the current one, or select id
//   axdrive panelkey|paneltype <pid> ..   as key and type, for the system's panels
//   axdrive front                         pid of the frontmost app
//   axdrive activate <pid>
//
// <role> is an AX role without "AX" (Button, TextField) or * for any; <name>
// matches the title, description or value exactly, or as a prefix with a
// trailing *.
import AppKit
import ApplicationServices
import Carbon

func die(_ message: String, _ code: Int32 = 1) -> Never {
  FileHandle.standardError.write((message + "\n").data(using: .utf8)!)
  exit(code)
}

func attr(_ e: AXUIElement, _ name: String) -> CFTypeRef? {
  var v: CFTypeRef?
  return AXUIElementCopyAttributeValue(e, name as CFString, &v) == .success ? v : nil
}
func str(_ e: AXUIElement, _ name: String) -> String {
  guard let v = attr(e, name) else { return "" }
  if let s = v as? String { return s }
  if let n = v as? NSNumber { return n.stringValue }
  return ""
}
func children(_ e: AXUIElement) -> [AXUIElement] { attr(e, "AXChildren") as? [AXUIElement] ?? [] }
func actions(_ e: AXUIElement) -> [String] {
  var v: CFArray?
  AXUIElementCopyActionNames(e, &v)
  return v as? [String] ?? []
}
func frame(_ e: AXUIElement) -> CGRect {
  var r = CGRect.zero
  if let p = attr(e, "AXPosition") { AXValueGetValue(p as! AXValue, .cgPoint, &r.origin) }
  if let s = attr(e, "AXSize") { AXValueGetValue(s as! AXValue, .cgSize, &r.size) }
  return r
}
func role(_ e: AXUIElement) -> String { String(str(e, "AXRole").dropFirst(2)) }
func oneLine(_ s: String) -> String {
  let t = s.replacingOccurrences(of: "\n", with: "\\n")
  return t.count > 160 ? String(t.prefix(160)) + "…" : t
}

func line(_ e: AXUIElement) -> String {
  var out = role(e)
  let sub = str(e, "AXSubrole")
  if !sub.isEmpty { out += "/" + sub.dropFirst(2) }
  for (key, name) in [("title", "AXTitle"), ("desc", "AXDescription"), ("value", "AXValue"),
    ("help", "AXHelp"), ("placeholder", "AXPlaceholderValue")] {
    let s = str(e, name)
    if !s.isEmpty { out += " \(key)=\"\(oneLine(s))\"" }
  }
  if str(e, "AXEnabled") == "0" { out += " disabled" }
  if str(e, "AXFocused") == "1" { out += " focused" }
  if str(e, "AXSelected") == "1" { out += " selected" }
  if str(e, "AXExpanded") == "1" { out += " expanded" }
  let a = actions(e).filter { $0 != "AXScrollToVisible" && $0 != "AXShowMenu" }
    .map { $0.hasPrefix("AX") ? String($0.dropFirst(2)) : "custom" }
  if !a.isEmpty { out += " [\(a.joined(separator: ","))]" }
  let f = frame(e)
  out += " @\(Int(f.minX)),\(Int(f.minY)),\(Int(f.width))x\(Int(f.height))"
  return out
}

func walk(_ e: AXUIElement, _ depth: Int, _ visit: (AXUIElement, Int) -> Void) {
  visit(e, depth)
  if depth < 60 { children(e).forEach { walk($0, depth + 1, visit) } }
}

// The app's windows and their content; the menu bar is read apart.
func roots(_ app: AXUIElement) -> [AXUIElement] {
  let windows = attr(app, "AXWindows") as? [AXUIElement] ?? []
  return windows.isEmpty ? children(app).filter { role($0) != "MenuBar" } : windows
}

func find(_ app: AXUIElement, _ wantRole: String, _ name: String, _ nth: Int) -> AXUIElement {
  let prefix = name.hasSuffix("*")
  let want = prefix ? String(name.dropLast()) : name
  var found: [AXUIElement] = []
  roots(app).forEach {
    walk($0, 0) { e, _ in
      guard wantRole == "*" || role(e) == wantRole else { return }
      let names = ["AXTitle", "AXDescription", "AXValue"].map { str(e, $0) }
      if names.contains(where: { prefix ? $0.hasPrefix(want) : $0 == want }) { found.append(e) }
    }
  }
  if found.count <= nth { die("not found: \(wantRole) \"\(name)\" #\(nth) (\(found.count) matches)", 2) }
  return found[nth]
}

func requireFront(_ pid: pid_t) {
  let front = frontPid()
  if front != pid { die("not frontmost: pid \(front) is, not \(pid); nothing sent", 3) }
}

// NSWorkspace's answer goes stale in a process with no run loop.
func frontPid() -> pid_t {
  RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.05))
  return NSWorkspace.shared.frontmostApplication?.processIdentifier ?? 0
}

let codes: [String: CGKeyCode] = [
  "a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12,
  "w": 13, "e": 14, "r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23,
  "=": 24, "9": 25, "7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31, "u": 32, "[": 33, "i": 34,
  "p": 35, "return": 36, "l": 37, "j": 38, "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44,
  "n": 45, "m": 46, ".": 47, "tab": 48, "space": 49, "`": 50, "delete": 51, "esc": 53, "left": 123,
  "right": 124, "down": 125, "up": 126, "home": 115, "end": 119, "pageup": 116, "pagedown": 121,
]

// global posts to the session instead of the app: the open and save panels run
// in a service of the system's, which events posted to the app never reach. The
// app must still be in front.
func send(_ pid: pid_t, _ code: CGKeyCode, _ flags: CGEventFlags, _ text: String? = nil, global: Bool = false) {
  requireFront(pid)
  let source = CGEventSource(stateID: .hidSystemState)
  for down in [true, false] {
    let e = CGEvent(keyboardEventSource: source, virtualKey: code, keyDown: down)!
    // A real arrow key carries these two, and input methods look at them.
    e.flags = (123...126).contains(code) ? flags.union([.maskSecondaryFn, .maskNumericPad]) : flags
    if let t = text {
      var units = Array(t.utf16)
      e.keyboardSetUnicodeString(stringLength: units.count, unicodeString: &units)
    }
    if global { e.post(tap: .cghidEventTap) } else { e.postToPid(pid) }
    usleep(8000)
  }
  usleep(20000)
}

let args = Array(CommandLine.arguments.dropFirst())
guard let command = args.first else { die("usage: see the header of axdrive.swift") }
if command == "trusted" {
  print(AXIsProcessTrusted() ? "trusted" : "not trusted: grant Accessibility to the process that runs this")
  exit(AXIsProcessTrusted() ? 0 : 4)
}
if command == "front" { print(frontPid()); exit(0) }
func sourceID(_ s: TISInputSource) -> String {
  Unmanaged<CFString>.fromOpaque(TISGetInputSourceProperty(s, kTISPropertyInputSourceID)).takeUnretainedValue() as String
}
if command == "inputsource" {
  if args.count > 1 {
    let filter = [kTISPropertyInputSourceID as String: args[1]] as CFDictionary
    // Enabled sources only: this never adds one.
    guard let list = TISCreateInputSourceList(filter, false)?.takeRetainedValue() as? [TISInputSource],
      let source = list.first, TISSelectInputSource(source) == noErr
    else { die("no enabled input source \(args[1])", 2) }
  }
  print(sourceID(TISCopyCurrentKeyboardInputSource().takeRetainedValue()))
  exit(0)
}
// The user's clipboard, every type of it, kept across a test of copy and paste.
if command == "clipboard" {
  guard args.count > 2 else { die("usage: axdrive clipboard save|restore <file>") }
  let board = NSPasteboard.general
  let file = URL(fileURLWithPath: args[2])
  if args[1] == "save" {
    let items = (board.pasteboardItems ?? []).map { item in
      Dictionary(uniqueKeysWithValues: item.types.compactMap { t in item.data(forType: t).map { (t.rawValue, $0) } })
    }
    let data = try! PropertyListSerialization.data(fromPropertyList: items, format: .binary, options: 0)
    FileManager.default.createFile(atPath: args[2], contents: data, attributes: [.posixPermissions: 0o600])
  } else {
    let items = try! PropertyListSerialization.propertyList(from: Data(contentsOf: file), format: nil) as! [[String: Data]]
    board.clearContents()
    board.writeObjects(items.map { types in
      let item = NSPasteboardItem()
      types.forEach { item.setData($0.value, forType: NSPasteboard.PasteboardType($0.key)) }
      return item
    })
    try? FileManager.default.removeItem(at: file)
  }
  exit(0)
}
if command == "layers" {
  let all = CGWindowListCopyWindowInfo([.optionOnScreenOnly], kCGNullWindowID) as? [[String: Any]] ?? []
  for w in all where args[1] == "*" || (w[kCGWindowOwnerName as String] as? String ?? "").contains(args[1]) {
    let b = w[kCGWindowBounds as String] as! [String: Any]
    let owner = w[kCGWindowOwnerName as String] as? String ?? ""
    print(w[kCGWindowNumber as String]!, b["X"]!, b["Y"]!, b["Width"]!, b["Height"]!, owner)
  }
  exit(0)
}
guard args.count > 1, let pid = pid_t(args[1]) else { die("usage: axdrive \(command) <pid> ...") }
let app = AXUIElementCreateApplication(pid)
let rest = Array(args.dropFirst(2))
func nth(_ i: Int) -> Int { rest.count > i ? Int(rest[i]) ?? 0 : 0 }

switch command {
case "dump":
  roots(app).forEach { walk($0, 0) { e, d in print(String(repeating: " ", count: d) + line(e)) } }
case "panel":
  // Reading every folder of the panel takes minutes, and they are the user's.
  func prune(_ e: AXUIElement, _ depth: Int) {
    print(String(repeating: " ", count: depth) + line(e))
    if !["SplitGroup", "Browser", "Outline", "Table", "List"].contains(role(e)) { children(e).forEach { prune($0, depth + 1) } }
  }
  roots(app).forEach { prune($0, 0) }
case "menubar":
  guard let bar = attr(app, "AXMenuBar") else { die("no menu bar") }
  // Not the Apple menu: it lists the user's recent apps and files.
  children(bar as! AXUIElement).dropFirst().forEach { walk($0, 0) { e, d in
    var s = str(e, "AXTitle")
    let key = str(e, "AXMenuItemCmdChar")
    if !key.isEmpty { s += "  cmd=\(key) mods=\(str(e, "AXMenuItemCmdModifiers"))" }
    if str(e, "AXEnabled") == "0" { s += "  disabled" }
    if role(e) != "Menu" { print(String(repeating: " ", count: d) + s) }
  } }
case "resize":
  guard let w = (attr(app, "AXWindows") as? [AXUIElement])?.first else { die("no window") }
  var size = CGSize(width: Double(rest[0])!, height: Double(rest[1])!)
  AXUIElementSetAttributeValue(w, "AXSize" as CFString, AXValueCreate(.cgSize, &size)!)
  print(line(w))
case "attr":
  guard let w = (attr(app, "AXWindows") as? [AXUIElement])?.first else { die("no window") }
  if rest.count > 1 {
    let err = AXUIElementSetAttributeValue(w, rest[0] as CFString, (rest[1] == "true") as CFBoolean)
    if err != .success { die("attr failed: \(err.rawValue)") }
  }
  print(str(w, rest[0]))
case "focused":
  guard let f = attr(app, "AXFocusedUIElement") else { die("nothing focused", 2) }
  print(line(f as! AXUIElement))
case "press", "focus", "action", "set":
  var at = 0
  var action = "AXPress"
  if command == "action" { action = rest[0]; at = 1 }
  guard rest.count > at + 1 else { die("usage: axdrive \(command) <pid> <role> <name>") }
  let extra = command == "set" ? 1 : 0
  let e = find(app, rest[at], rest[at + 1], nth(at + 2 + extra))
  let err: AXError
  if command == "focus" {
    err = AXUIElementSetAttributeValue(e, "AXFocused" as CFString, kCFBooleanTrue)
  } else if command == "set" {
    err = AXUIElementSetAttributeValue(e, "AXValue" as CFString, rest[at + 2] as CFString)
  } else {
    err = AXUIElementPerformAction(e, action as CFString)
  }
  if err != .success { die("\(command) failed: \(err.rawValue) on \(line(e))") }
  print(line(e))
case "menu":
  guard let bar = attr(app, "AXMenuBar"), rest.count > 1 else { die("usage: axdrive menu <pid> <menu> <item>") }
  guard let top = children(bar as! AXUIElement).first(where: { str($0, "AXTitle") == rest[0] }),
    let item = children(top).flatMap(children).first(where: { str($0, "AXTitle") == rest[1] })
  else { die("no menu item \(rest)", 2) }
  let err = AXUIElementPerformAction(item, "AXPress" as CFString)
  if err != .success { die("menu failed: \(err.rawValue)") }
case "key", "panelkey":
  var flags: CGEventFlags = []
  var parts = rest[0].split(separator: "+").map(String.init)
  let key = parts.popLast() ?? ""
  for m in parts {
    switch m {
    case "cmd": flags.insert(.maskCommand)
    case "shift": flags.insert(.maskShift)
    case "alt": flags.insert(.maskAlternate)
    case "ctrl": flags.insert(.maskControl)
    default: die("unknown modifier \(m)")
    }
  }
  guard let code = codes[key] else { die("unknown key \(key)") }
  send(pid, code, flags, global: command == "panelkey")
case "type", "paneltype":
  let global = command == "paneltype"
  for c in rest[0] {
    let s = String(c)
    let shifted = s != s.lowercased()
    if c == "\n" { send(pid, codes["return"]!, [], global: global) }
    else if let code = codes[s.lowercased()], s != " " { send(pid, code, shifted ? .maskShift : [], s, global: global) }
    else { send(pid, c == " " ? 49 : 0, [], s, global: global) }
  }
case "click", "drag":
  requireFront(pid)
  let p = CGPoint(x: Double(rest[0])!, y: Double(rest[1])!)
  let right = command == "click" && rest.count > 2 && rest[2] == "right"
  let button: CGMouseButton = right ? .right : .left
  func mouse(_ type: CGEventType, _ at: CGPoint) {
    CGEvent(mouseEventSource: nil, mouseType: type, mouseCursorPosition: at, mouseButton: button)!.post(tap: .cghidEventTap)
    usleep(40000)
  }
  mouse(.mouseMoved, p)
  mouse(right ? .rightMouseDown : .leftMouseDown, p)
  if command == "drag" {
    let q = CGPoint(x: Double(rest[2])!, y: Double(rest[3])!)
    for i in 1...10 { mouse(.leftMouseDragged, CGPoint(x: p.x + (q.x - p.x) * Double(i) / 10, y: p.y + (q.y - p.y) * Double(i) / 10)) }
    mouse(.leftMouseUp, q)
  } else {
    mouse(right ? .rightMouseUp : .leftMouseUp, p)
  }
case "window":
  let all = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
  // Largest first: full screen adds a title bar window of the app's own.
  func area(_ w: [String: Any]) -> Double {
    let b = w[kCGWindowBounds as String] as! [String: Any]
    return (b["Width"] as! Double) * (b["Height"] as! Double)
  }
  let mine = all.filter { ($0[kCGWindowOwnerPID as String] as? pid_t) == pid && ($0[kCGWindowLayer as String] as? Int) == 0 }
  for w in mine.sorted(by: { area($0) > area($1) }) {
    let b = w[kCGWindowBounds as String] as! [String: Any]
    print(w[kCGWindowNumber as String]!, b["X"]!, b["Y"]!, b["Width"]!, b["Height"]!)
  }
case "activate":
  guard let running = NSRunningApplication(processIdentifier: pid) else { die("no app \(pid)") }
  // macOS 14+ lets a background process ask only; the AX frontmost
  // attribute is honoured for a trusted one.
  running.activate()
  AXUIElementSetAttributeValue(app, "AXFrontmost" as CFString, kCFBooleanTrue)
  usleep(300000)
  if frontPid() != pid { die("could not bring \(pid) to the front", 3) }
default:
  die("unknown command \(command)")
}
