# macOS notch quota widget

`ass daemon` starts a macOS accessory process without the TUI, Dock icon or login changes. Run it in the foreground and stop it with Ctrl+C or SIGTERM.

The widget renders up to two providers around the notch. A provider with a known remaining percentage counts as active. The first active provider goes on the left; a second goes on the right. With more than two, keep the first two in registration order. For each, show only the lower of the available `5h` and `7d` percentages (`5h` wins ties). A missing percentage is not zero. A weekly-only provider shows `7d`. Use compact ASCII badges at the outer edges of the wings: `[C] 42% 7d` on the left and `5h 73% [A]` on the right. Do not bundle brand images.

The daemon uses the same quota use case as the TUI. It reads on startup and once a minute. A historical reading or a last known result kept after a refresh failure is marked with `*`. Codex is the only provider wired today; the second wing stays empty until another quota reader is wired.

An AppKit panel draws above the menu bar and passes pointer events through. Calculate separate notch, left and right rectangles from the native screen frame, top safe area and widths of the two unobscured top areas (the approach in Agent Sessions’ `QuotaStripGeometry.swift`). Each wing is 104 pt or the available width on its side, whichever is smaller. On a notchless screen, use a 24 pt virtual gap centered in the menu bar. No hover panel, installer, or new dependencies. The widget needs a cgo-enabled macOS build; other builds report that the command is unavailable.
