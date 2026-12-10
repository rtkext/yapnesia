# Compact quota badge priority and contrast

- [x] Use local prompt timestamps as the tie-break after token rate. In idle, show the latest-used accounts with a known reading first. Verify both rules and make sure activity from the future cannot qualify a provider.
- [x] Make the leading menu bar badge easier to read with larger digits and icons, native text contrast and warning colors only for low remaining quota. Put age information in details and retain the notch styling. Check the AppKit presenter and run the Go build, vet, and race suite.
