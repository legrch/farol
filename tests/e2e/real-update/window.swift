// Reads and presses the controls of one running app through the accessibility
// tree, as an assistive client does. The app is not changed and hears nothing
// but ordinary presses.
//
//   window trusted
//   window ask <pid>       (once for each process, before its pages are read)
//   window tree <pid>
//   window press <pid> <role> <name>
//   window menu <pid> <name>
import ApplicationServices
import Foundation

func text(_ element: AXUIElement, _ name: String) -> String {
  var value: CFTypeRef?
  guard AXUIElementCopyAttributeValue(element, name as CFString, &value) == .success, let value else { return "" }
  if let string = value as? String { return string }
  if let number = value as? NSNumber { return number.stringValue }
  return ""
}

func elements(_ element: AXUIElement, _ name: String) -> [AXUIElement] {
  var value: CFTypeRef?
  guard AXUIElementCopyAttributeValue(element, name as CFString, &value) == .success else { return [] }
  return value as? [AXUIElement] ?? []
}

func named(_ element: AXUIElement) -> String {
  for name in [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute] {
    let found = text(element, name)
    if !found.isEmpty { return found }
  }
  return ""
}

func enabled(_ element: AXUIElement) -> Bool { text(element, kAXEnabledAttribute) != "0" }

/// Depth first, bounded: a page can be large and must not hold the journey.
func walk(_ element: AXUIElement, _ depth: Int, _ left: inout Int, _ visit: (AXUIElement, Int) -> Bool) -> Bool {
  if left == 0 || depth > 60 { return false }
  left -= 1
  if visit(element, depth) { return true }
  for child in elements(element, kAXChildrenAttribute) where walk(child, depth + 1, &left, visit) { return true }
  return false
}

func fail(_ message: String) -> Never {
  FileHandle.standardError.write(Data((message + "\n").utf8))
  exit(1)
}

func press(_ element: AXUIElement) {
  if !enabled(element) { fail("DISABLED") }
  let result = AXUIElementPerformAction(element, kAXPressAction as CFString)
  if result != .success { fail("PRESS_REFUSED \(result.rawValue)") }
  print("pressed \(text(element, kAXRoleAttribute)) \(named(element))")
}

let arguments = Array(CommandLine.arguments.dropFirst())
if arguments == ["trusted"] {
  print(AXIsProcessTrusted())
  exit(0)
}
guard arguments.count >= 2, let pid = pid_t(arguments[1]) else { fail("USAGE") }
let app = AXUIElementCreateApplication(pid)
AXUIElementSetMessagingTimeout(app, 10)
var left = 6000

switch (arguments[0], arguments.count) {
case ("ask", 2):
  // Chromium builds the tree of its pages only for a client that asks for it.
  let result = AXUIElementSetAttributeValue(app, "AXManualAccessibility" as CFString, kCFBooleanTrue)
  print("asked \(result.rawValue)")
case ("tree", 2):
  let windows = elements(app, kAXWindowsAttribute)
  print("windows \(windows.count)")
  for window in windows {
    _ = walk(window, 0, &left) { element, depth in
      let role = text(element, kAXRoleAttribute)
      let name = named(element).replacingOccurrences(of: "\n", with: " ")
      if !name.isEmpty || depth == 0 {
        print("\(role)\t\(enabled(element) ? "on" : "off")\t\(name.prefix(300))")
      }
      return false
    }
  }
case ("press", 4):
  for window in elements(app, kAXWindowsAttribute) {
    var found: AXUIElement?
    _ = walk(window, 0, &left) { element, _ in
      guard text(element, kAXRoleAttribute) == arguments[2], named(element) == arguments[3] else { return false }
      found = element
      return true
    }
    if let found {
      press(found)
      exit(0)
    }
  }
  fail("NOT_FOUND")
case ("menu", 3):
  var bar: CFTypeRef?
  guard AXUIElementCopyAttributeValue(app, kAXMenuBarAttribute as CFString, &bar) == .success, let bar else { fail("NO_MENU_BAR") }
  var found: AXUIElement?
  _ = walk(bar as! AXUIElement, 0, &left) { element, _ in
    guard text(element, kAXRoleAttribute) == "AXMenuItem", named(element) == arguments[2] else { return false }
    found = element
    return true
  }
  guard let found else { fail("NOT_FOUND") }
  press(found)
default:
  fail("USAGE")
}
