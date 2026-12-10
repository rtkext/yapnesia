# OpenRouter Key Budget Implementation Plan

**Goal:** Display the configured inference API key's remaining USD budget in :quota and expanded notch quota mode. Do not query account credits or read credentials from OpenCode.

1. Add transport fixtures for a capped key, known zero, no cap, malformed/missing fields, and 429. Implement the budget port and OpenRouter adapter with a fixed GET endpoint, bounded response, timeout and independent retry delay.
2. Register the optional environment-configured reader with Fx. Add a shared display state that preserves the last reading across errors. Verify fresh, stale, uncapped and inactive rendering.
3. Draw a separate row in :quota and the expanded quota widget; no OpenRouter badge and no changes to Alt token rates. Verify the default path does not make requests without a key, run the race suite and exercise AppKit offscreen.
