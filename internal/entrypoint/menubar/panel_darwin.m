//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#include "_cgo_export.h"

static NSPanel *panel;
static NSTextField *leftLabel, *rightLabel;

static NSView *makeWing(NSTextField **label, BOOL mirrored) {
    NSView *wing = [[[NSView alloc] initWithFrame:NSZeroRect] autorelease];
    wing.wantsLayer = YES;
    wing.layer.backgroundColor = NSColor.blackColor.CGColor;
    wing.layer.cornerRadius = 4;
    *label = [NSTextField labelWithString:@""];
    (*label).textColor = NSColor.whiteColor;
    (*label).font = [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightMedium];
    (*label).maximumNumberOfLines = 1;
    (*label).alignment = mirrored ? NSTextAlignmentRight : NSTextAlignmentLeft;
    (*label).lineBreakMode = mirrored ? NSLineBreakByTruncatingHead : NSLineBreakByTruncatingTail;
    [wing addSubview:*label];
    return wing;
}

static AssNotchLayout layoutForScreen(NSScreen *screen) {
    NSRect frame = screen.frame;
    CGFloat safeTop = 0, leftWidth = 0, rightWidth = 0;
    if (@available(macOS 12.0, *)) {
        safeTop = screen.safeAreaInsets.top;
        NSRect left = screen.auxiliaryTopLeftArea, right = screen.auxiliaryTopRightArea;
        leftWidth = NSIsEmptyRect(left) ? 0 : NSWidth(left);
        rightWidth = NSIsEmptyRect(right) ? 0 : NSWidth(right);
    }
    return ass_notch_layout((AssRect){NSMinX(frame), NSMinY(frame), NSWidth(frame), NSHeight(frame)},
                            NSMaxY(screen.visibleFrame), safeTop, leftWidth, rightWidth);
}

static NSRect nativeRect(AssRect r) {
    return NSMakeRect(r.x, r.y, r.width, r.height);
}

static void layoutWing(NSTextField *label, NSRect wing, NSRect frame) {
    label.superview.hidden = NSIsEmptyRect(wing);
    if (label.superview.hidden) return;
    label.superview.frame = NSOffsetRect(wing, -NSMinX(frame), -NSMinY(frame));
    CGFloat inset = MIN(6, NSWidth(wing) / 4);
    CGFloat height = MIN(label.intrinsicContentSize.height, NSHeight(wing));
    label.frame = NSMakeRect(inset, (NSHeight(wing) - height) / 2, NSWidth(wing) - 2 * inset, height);
}

static void placePanel(void) {
    if (leftLabel.stringValue.length == 0 && rightLabel.stringValue.length == 0) {
        [panel orderOut:nil];
        return;
    }
    NSScreen *screen = NSScreen.mainScreen ?: NSScreen.screens.firstObject;
    if (screen == nil) {
        [panel orderOut:nil];
        return;
    }
    AssNotchLayout layout = layoutForScreen(screen);
    if (layout.isVirtual) {
        for (NSScreen *candidate in NSScreen.screens) {
            if (candidate == screen) continue;
            AssNotchLayout measured = layoutForScreen(candidate);
            if (!measured.isVirtual) {
                layout = measured;
                break;
            }
        }
    }
    NSRect left = leftLabel.stringValue.length ? nativeRect(layout.left) : NSZeroRect;
    NSRect right = rightLabel.stringValue.length ? nativeRect(layout.right) : NSZeroRect;
    NSRect frame = NSUnionRect(nativeRect(layout.notch), NSUnionRect(left, right));
    [panel setFrame:frame display:YES];
    layoutWing(leftLabel, left, frame);
    layoutWing(rightLabel, right, frame);
    [panel orderFrontRegardless];
}

int ass_quota_panel_prepare(void) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        return NSScreen.screens.count > 0 && [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
    }
}

void ass_quota_panel_run(void) {
    @autoreleasepool {
        panel = [[NSPanel alloc] initWithContentRect:NSZeroRect
                                          styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                            backing:NSBackingStoreBuffered defer:NO];
        panel.releasedWhenClosed = NO;
        panel.opaque = NO;
        panel.backgroundColor = NSColor.clearColor;
        panel.hasShadow = NO;
        panel.hidesOnDeactivate = NO;
        panel.ignoresMouseEvents = YES;
        panel.level = NSStatusWindowLevel;
        panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
                                   NSWindowCollectionBehaviorStationary |
                                   NSWindowCollectionBehaviorFullScreenAuxiliary |
                                   NSWindowCollectionBehaviorIgnoresCycle;
        [panel.contentView addSubview:makeWing(&leftLabel, NO)];
        [panel.contentView addSubview:makeWing(&rightLabel, YES)];
        NSNotificationCenter *center = NSNotificationCenter.defaultCenter;
        id screenObserver = [center addObserverForName:NSApplicationDidChangeScreenParametersNotification
                                               object:nil queue:NSOperationQueue.mainQueue
                                           usingBlock:^(NSNotification *note) { placePanel(); }];
        [NSApp run];
        [center removeObserver:screenObserver];
        [panel close];
        [panel release];
        panel = nil;
        leftLabel = rightLabel = nil;
    }
}

void ass_quota_panel_update(const char *left, const char *right) {
    @autoreleasepool {
        NSString *leftText = [NSString stringWithUTF8String:left] ?: @"";
        NSString *rightText = [NSString stringWithUTF8String:right] ?: @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            leftLabel.stringValue = leftText;
            rightLabel.stringValue = rightText;
            placePanel();
        });
    }
}

void ass_quota_panel_stop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp stop:nil];
        // stop: takes effect after the next AppKit event.
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                          location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0
                                           context:nil subtype:0 data1:0 data2:0] atStart:YES];
    });
}
