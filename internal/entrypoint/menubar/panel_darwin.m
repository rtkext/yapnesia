//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#include "_cgo_export.h"

static NSPanel *panel;
static NSPanel *badgePanels[2];
static NSStatusItem *statusItem;
static NSPopover *statusPopover;
static NSSegmentedControl *statusModes;
static NSScrollView *statusScroll;
static NSTextField *statusDetails;
static NSMutableDictionary<NSString *, NSDictionary<NSString *, id> *> *brands;
static NSTextField *detailsLabel;
static NSView *notchBackdrop;
static CAShapeLayer *notchShape;
static NSTimer *hoverTimer;
static NSRect activationHit, detailsHit;
static YapnesiaWidgetPlacement placement;
static BOOL expanded;
static BOOL usageMode, widgetIdle;
static NSAttributedString *quotaText, *usageText;
static NSDictionary<NSString *, NSString *> *usageTotals;
static const CGFloat detailsInset = 8;
static const CGFloat notchFlare = 16;
static const CGFloat hoverPadding = 16;
static const CGFloat closedFlare = 6;
static const CGFloat closedCorner = 10;
static const CGFloat badgeInset = 6;
static const CGFloat badgeIconSize = 10;
static const CGFloat badgeIconGap = 3;
static const CGFloat statusIconSize = 12;

typedef struct {
    NSTextField *label;
    NSImageView *icon;
    BOOL mirrored;
} PanelWing;
static PanelWing leftWing, rightWing;

typedef struct {
    NSString *mark, *period;
    double remaining;
    BOOL stale, activityOnly;
} QuotaBadge;
static QuotaBadge quotaBadges[2];

static void toggleUsage(void);
static void selectUsage(BOOL sessions);
static void toggleStatusPopover(NSStatusBarButton *button);

@interface YapnesiaStatusActions : NSObject
@end
@implementation YapnesiaStatusActions
- (void)clickStatusItem:(NSStatusBarButton *)button {
    NSEvent *event = NSApp.currentEvent;
    // macOS may synthesize a plain click for a status item; the live input state survives.
    BOOL secondary = event.type == NSEventTypeRightMouseDown || event.type == NSEventTypeRightMouseUp ||
        (NSEvent.pressedMouseButtons & (1UL << 1)) ||
        ((event.modifierFlags | NSEvent.modifierFlags) & NSEventModifierFlagControl);
    if (!secondary) {
        toggleStatusPopover(button);
        return;
    }
    [statusPopover close];
    NSMenu *menu = [[[NSMenu alloc] initWithTitle:@"Yapnesia Widget"] autorelease];
    NSMenuItem *quit = [menu addItemWithTitle:@"Quit Yapnesia Widget" action:@selector(quitWidget:) keyEquivalent:@""];
    quit.target = self;
    [button highlight:YES];
    [menu popUpMenuPositioningItem:nil atLocation:button.window.frame.origin inView:nil];
    [button highlight:NO];
}
- (void)quitWidget:(NSMenuItem *)sender { yapnesia_quota_panel_stop(); }
- (void)selectMode:(NSSegmentedControl *)sender { selectUsage(sender.selectedSegment == 1); }
@end
static YapnesiaStatusActions *statusActions;

@interface YapnesiaBadgeButton : NSButton
@end
@implementation YapnesiaBadgeButton
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (void)switchMode:(id)sender { toggleUsage(); }
@end

static NSPanel *makeBadgePanel(void) {
    NSPanel *hit = [[NSPanel alloc] initWithContentRect:NSZeroRect
                                            styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                              backing:NSBackingStoreBuffered defer:NO];
    hit.releasedWhenClosed = NO;
    hit.opaque = NO;
    hit.hasShadow = NO;
    hit.hidesOnDeactivate = NO;
    hit.becomesKeyOnlyIfNeeded = YES;
    hit.level = panel.level + 1;
    hit.collectionBehavior = panel.collectionBehavior;
    // Keep a hit surface without visibly changing the badge underneath it.
    hit.backgroundColor = [NSColor.blackColor colorWithAlphaComponent:0.01];
    YapnesiaBadgeButton *button = [[[YapnesiaBadgeButton alloc] initWithFrame:hit.contentView.bounds] autorelease];
    button.transparent = YES;
    button.target = button;
    button.action = @selector(switchMode:);
    button.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    [hit.contentView addSubview:button];
    return hit;
}

static void layoutBadgePanel(NSPanel *hit, NSRect badge) {
    if (NSIsEmptyRect(badge)) {
        [hit orderOut:nil];
        return;
    }
    NSButton *button = hit.contentView.subviews.firstObject;
    [button setAccessibilityLabel:usageMode ? @"Show quota limits" : @"Show session token rates"];
    [hit setFrame:badge display:YES];
    [hit orderFrontRegardless];
}

static NSView *makeWing(PanelWing *content, BOOL mirrored) {
    NSView *wing = [[[NSView alloc] initWithFrame:NSZeroRect] autorelease];
    wing.wantsLayer = YES;
    wing.layer.cornerRadius = 4;
    content->mirrored = mirrored;
    content->label = [NSTextField labelWithString:@""];
    content->label.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightMedium];
    content->label.maximumNumberOfLines = 1;
    content->label.alignment = mirrored ? NSTextAlignmentRight : NSTextAlignmentLeft;
    content->label.lineBreakMode = mirrored ? NSLineBreakByTruncatingHead : NSLineBreakByTruncatingTail;
    content->icon = [[[NSImageView alloc] initWithFrame:NSZeroRect] autorelease];
    content->icon.imageScaling = NSImageScaleProportionallyUpOrDown;
    content->icon.contentTintColor = NSColor.whiteColor;
    content->icon.hidden = YES;
    [content->icon setAccessibilityElement:NO];
    [wing addSubview:content->label];
    [wing addSubview:content->icon];
    return wing;
}

static NSColor *remainingColor(double remaining, BOOL stale) {
    NSColor *color = remaining <= 10 ? NSColor.systemRedColor : remaining <= 30 ? NSColor.systemYellowColor
        : [NSColor colorWithSRGBRed:0.36 green:0.84 blue:0.62 alpha:1.0];
    return stale ? [color colorWithAlphaComponent:0.65] : color;
}

static void setWingValue(PanelWing *wing, NSString *mark, NSString *period, double remaining, BOOL stale, NSString *rate, BOOL activityOnly) {
    NSTextField *label = wing->label;
    NSDictionary<NSString *, id> *brand = brands[mark];
    NSImage *logo = brand[@"logo"];
    BOOL hasLogo = period.length > 0 && logo != nil;
    wing->icon.image = logo;
    wing->icon.hidden = !hasLogo;
    if (period.length == 0) {
        label.stringValue = @"";
        [label setAccessibilityLabel:nil];
        return;
    }

    NSString *number = rate ?: [NSString stringWithFormat:@"%.0f%%", remaining];
    NSString *tag = stale ? [period stringByAppendingString:@"*"] : period;
    NSString *badge = hasLogo || mark.length == 0 ? @"" : [NSString stringWithFormat:wing->mirrored ? @" [%@]" : @"[%@] ", mark];
    NSString *line = activityOnly ? (wing->mirrored ? [tag stringByAppendingString:badge] : [badge stringByAppendingString:tag])
                     : wing->mirrored ? (rate ? [NSString stringWithFormat:@"%@ %@%@", number, tag, badge]
                                           : [NSString stringWithFormat:@"%@ %@%@", tag, number, badge])
                                    : [NSString stringWithFormat:@"%@%@ %@", badge, number, tag];
    NSMutableParagraphStyle *paragraph = [[[NSMutableParagraphStyle alloc] init] autorelease];
    paragraph.alignment = label.alignment;
    paragraph.lineBreakMode = label.lineBreakMode;
    NSColor *muted = [NSColor.whiteColor colorWithAlphaComponent:0.60];
    NSMutableAttributedString *value = [[[NSMutableAttributedString alloc] initWithString:line attributes:@{
        NSFontAttributeName: label.font, NSForegroundColorAttributeName: muted, NSParagraphStyleAttributeName: paragraph
    }] autorelease];
    if (!activityOnly) {
        NSUInteger numberStart = wing->mirrored ? (rate ? 0 : tag.length + 1) : badge.length;
        NSRange numberRange = NSMakeRange(numberStart, number.length);
        NSUInteger tagStart = wing->mirrored && !rate ? 0 : NSMaxRange(numberRange) + 1;
        NSColor *color = rate ? ([rate isEqualToString:@"—"] ? muted : NSColor.systemOrangeColor)
                              : remainingColor(remaining, stale);
        [value addAttribute:NSForegroundColorAttributeName value:color range:numberRange];
        [value addAttribute:NSFontAttributeName value:[NSFont monospacedSystemFontOfSize:9 weight:NSFontWeightRegular]
                       range:NSMakeRange(tagStart, tag.length)];
    }
    label.attributedStringValue = value;
    NSString *provider = brand[@"name"] ?: mark;
    [label setAccessibilityLabel:mark.length == 0 ? @"No active harnesses" : activityOnly ? [NSString stringWithFormat:@"%@ session activity, quota unavailable", provider]
        : rate ? [NSString stringWithFormat:@"%@, %@ tokens per hour", provider, number]
        : [NSString stringWithFormat:@"%@, %@ remaining, %@%@", provider, number, period, stale ? @", last reading" : @""]];
}

static CGFloat badgeWidth(PanelWing *wing, CGFloat scale) {
    if (wing->label.stringValue.length == 0) return 0;
    CGFloat iconWidth = wing->icon.hidden ? 0 : badgeIconSize + badgeIconGap;
    // The cell includes drawing insets omitted by the field's intrinsic width.
    CGFloat width = wing->label.cell.cellSize.width + 2 * badgeInset + iconWidth;
    return ceil(width * scale) / scale;
}

static YapnesiaNotchLayout layoutForScreen(NSScreen *screen) {
    NSRect frame = screen.frame;
    CGFloat safeTop = 0, leftWidth = 0, rightWidth = 0;
    if (@available(macOS 12.0, *)) {
        safeTop = screen.safeAreaInsets.top;
        NSRect left = screen.auxiliaryTopLeftArea, right = screen.auxiliaryTopRightArea;
        leftWidth = NSIsEmptyRect(left) ? 0 : NSWidth(left);
        rightWidth = NSIsEmptyRect(right) ? 0 : NSWidth(right);
    }
    CGFloat scale = MAX(1, screen.backingScaleFactor);
    return yapnesia_notch_layout((YapnesiaRect){NSMinX(frame), NSMinY(frame), NSWidth(frame), NSHeight(frame)},
                            safeTop, leftWidth, rightWidth,
                            badgeWidth(&leftWing, scale), badgeWidth(&rightWing, scale), scale);
}

static uint32_t displayID(NSScreen *screen) {
    return [screen.deviceDescription[@"NSScreenNumber"] unsignedIntValue];
}

static NSScreen *targetScreen(void) {
    NSArray<NSScreen *> *screens = NSScreen.screens;
    YapnesiaWidgetDisplay displays[MAX(screens.count, 1)];
    NSUInteger count = 0;
    for (NSScreen *screen in screens) {
        uint32_t identifier = displayID(screen);
        if (identifier != 0) {
            displays[count++] = (YapnesiaWidgetDisplay){identifier, layoutForScreen(screen).notch.width > 0};
        }
    }
    placement = yapnesia_widget_placement(displays, (int)count, displayID(NSScreen.mainScreen), placement);
    for (NSScreen *screen in screens) {
        if (displayID(screen) == placement.display) return screen;
    }
    return nil;
}

static NSRect nativeRect(YapnesiaRect r) {
    return NSMakeRect(r.x, r.y, r.width, r.height);
}

static void layoutWing(PanelWing *content, NSRect wing, NSRect frame) {
    NSTextField *label = content->label;
    label.superview.hidden = NSIsEmptyRect(wing);
    if (label.superview.hidden) return;
    label.superview.frame = NSOffsetRect(wing, -NSMinX(frame), -NSMinY(frame));
    CGFloat inset = MIN(badgeInset, NSWidth(wing) / 4);
    CGFloat height = MIN(label.intrinsicContentSize.height, NSHeight(wing));
    CGFloat textX = inset, textWidth = NSWidth(wing) - 2 * inset;
    if (!content->icon.hidden) {
        CGFloat size = MIN(badgeIconSize, MIN(NSHeight(wing), textWidth));
        CGFloat iconX = content->mirrored ? NSWidth(wing) - inset - size : inset;
        content->icon.frame = NSMakeRect(iconX, (NSHeight(wing) - size) / 2, size, size);
        CGFloat reserved = MIN(textWidth, size + badgeIconGap);
        if (!content->mirrored) textX += reserved;
        textWidth -= reserved;
    }
    label.frame = NSMakeRect(textX, (NSHeight(wing) - height) / 2, textWidth, height);
}

static NSRect detailsBelow(NSRect header, NSRect screen, CGFloat visibleBottom) {
    const CGFloat padding = 2 * detailsInset;
    if (NSWidth(screen) <= padding || NSMinY(header) - visibleBottom <= padding) return NSZeroRect;
    // Measure the wrapping field, including its text insets and inline gauges.
    NSSize natural = [detailsLabel sizeThatFits:NSMakeSize(NSWidth(screen) - padding, CGFLOAT_MAX)];
    CGFloat width = MIN(NSWidth(screen), MAX(NSWidth(header), ceil(natural.width) + padding));
    NSSize fitted = [detailsLabel sizeThatFits:NSMakeSize(width - padding, CGFLOAT_MAX)];
    // shortcut: the hover panel is non-scrollable; use :usage for lists taller than the screen.
    CGFloat height = MIN(NSMinY(header) - visibleBottom, ceil(fitted.height) + padding);
    CGFloat x = MIN(MAX(NSMidX(header) - width / 2, NSMinX(screen)), NSMaxX(screen) - width);
    return NSMakeRect(x, NSMinY(header) - height, width, height);
}

static void layoutBackdrop(NSRect frame, NSRect header, YapnesiaNotchLayout layout, CGFloat scale) {
    BOOL open = !NSIsEmptyRect(detailsHit);
    BOOL hasLeft = layout.left.width > 0;
    BOOL hasRight = layout.right.width > 0;
    notchBackdrop.frame = NSMakeRect(0, 0, NSWidth(frame), NSHeight(frame));
    notchShape.contentsScale = scale;
    notchShape.frame = notchBackdrop.bounds;
    notchShape.strokeColor = open ? [NSColor.whiteColor colorWithAlphaComponent:0.10].CGColor : NULL;
    NSRect body = open ? detailsHit : header;
    CGFloat left = MAX(0, NSMinX(body) - NSMinX(frame));
    CGFloat right = MIN(NSWidth(frame), NSMaxX(body) - NSMinX(frame));
    CGFloat height = NSHeight(frame);
    CGFloat top = MIN(open ? notchFlare : closedFlare, height / 4);
    CGFloat bottom = MIN(open ? 22 : closedCorner, MIN(height / (open ? 4 : 3), (right - left) / 2));
    CGFloat leftTop = open || hasLeft ? MIN(top, left) : 0;
    CGFloat rightTop = open || hasRight ? MIN(top, NSWidth(frame) - right) : 0;
    CGFloat leftBottom = open ? bottom : MIN(bottom, layout.left.width / 4);
    CGFloat rightBottom = open ? bottom : MIN(bottom, layout.right.width / 4);
    CGMutablePathRef path = CGPathCreateMutable();
    CGPathMoveToPoint(path, NULL, left - leftTop, height);
    CGPathAddQuadCurveToPoint(path, NULL, left, height, left, height - leftTop);
    CGPathAddLineToPoint(path, NULL, left, leftBottom);
    CGPathAddQuadCurveToPoint(path, NULL, left, 0, left + leftBottom, 0);
    CGPathAddLineToPoint(path, NULL, right - rightBottom, 0);
    CGPathAddQuadCurveToPoint(path, NULL, right, 0, right, rightBottom);
    CGPathAddLineToPoint(path, NULL, right, height - rightTop);
    CGPathAddQuadCurveToPoint(path, NULL, right, height, right + rightTop, height);
    CGPathCloseSubpath(path);
    notchShape.path = path;
    CGPathRelease(path);
}

static void updateStatusItem(void);
static void removeStatusItem(void);
static void placePanel(void);

static void updateHover(NSPoint point) {
    NSPoint local = NSMakePoint(point.x - NSMinX(panel.frame), point.y - NSMinY(panel.frame));
    BOOL next = NSPointInRect(point, activationHit) ||
                (expanded && notchShape.path != NULL && CGPathContainsPoint(notchShape.path, NULL, local, false));
    if (next != expanded) {
        expanded = next;
        if (expanded && !usageMode) yapnesia_expand_quota();
        placePanel();
    }
}

static void hideNotchPanel(void) {
    [hoverTimer invalidate];
    hoverTimer = nil;
    expanded = NO;
    activationHit = detailsHit = NSZeroRect;
    [panel orderOut:nil];
    [badgePanels[0] orderOut:nil];
    [badgePanels[1] orderOut:nil];
}

static void placePanel(void) {
    NSScreen *screen = targetScreen();
    if (screen != nil) updateStatusItem();
    else removeStatusItem();
    if (screen == nil || !placement.notched || leftWing.label.stringValue.length == 0) {
        hideNotchPanel();
        return;
    }

    YapnesiaNotchLayout layout = layoutForScreen(screen);
    CGFloat scale = MAX(1, screen.backingScaleFactor);
    NSRect available = screen.frame;
    NSRect left = nativeRect(layout.left), right = nativeRect(layout.right);
    NSRect header = NSUnionRect(nativeRect(layout.notch), NSUnionRect(left, right));
    activationHit = NSIntersectionRect(NSInsetRect(header, -hoverPadding, -hoverPadding), available);
    detailsHit = expanded && detailsLabel.stringValue.length
        ? detailsBelow(header, available, NSMinY(screen.visibleFrame)) : NSZeroRect;
    BOOL open = !NSIsEmptyRect(detailsHit);
    NSRect frame = NSUnionRect(header, detailsHit);
    frame = NSIntersectionRect(NSInsetRect(frame, open ? -notchFlare : -closedFlare, 0), available);
    [CATransaction begin];
    [CATransaction setDisableActions:YES];
    [panel setFrame:frame display:NO];
    layoutBackdrop(frame, header, layout, scale);
    layoutWing(&leftWing, left, frame);
    layoutWing(&rightWing, right, frame);
    NSView *body = detailsLabel.superview;
    body.hidden = NSIsEmptyRect(detailsHit);
    if (!body.hidden) {
        body.frame = NSOffsetRect(detailsHit, -NSMinX(frame), -NSMinY(frame));
        detailsLabel.frame = NSInsetRect(body.bounds, detailsInset, detailsInset);
    }
    [CATransaction commit];
    [panel.contentView setNeedsDisplay:YES];
    [panel orderFrontRegardless];
    if (!open) {
        // Keep the translucent click targets inside the rounded silhouette.
        left = NSIntersectionRect(left, NSOffsetRect(left, MIN(closedCorner, NSWidth(left) / 4), 0));
        right = NSIntersectionRect(right, NSOffsetRect(right, -MIN(closedCorner, NSWidth(right) / 4), 0));
    }
    layoutBadgePanel(badgePanels[0], left);
    layoutBadgePanel(badgePanels[1], right);
    if (hoverTimer == nil) {
        // Reading the pointer position keeps the panel click-through without an event monitor.
        hoverTimer = [NSTimer timerWithTimeInterval:0.1 repeats:YES block:^(NSTimer *timer) {
            updateHover(NSEvent.mouseLocation);
        }];
        hoverTimer.tolerance = 0.02;
        [NSRunLoop.mainRunLoop addTimer:hoverTimer forMode:NSRunLoopCommonModes];
    }
}

static NSArray<NSDictionary *> *decodeDetails(const YapnesiaQuotaDetail *details, NSUInteger count) {
    NSMutableArray *rows = [NSMutableArray arrayWithCapacity:count];
    for (NSUInteger i = 0; i < count; i++) {
        YapnesiaQuotaDetail row = details[i];
        [rows addObject:@{@"group": [NSString stringWithUTF8String:row.group] ?: @"",
                          @"period": [NSString stringWithUTF8String:row.period] ?: @"",
                          @"reset": [NSString stringWithUTF8String:row.reset] ?: @"",
                          @"remaining": row.known ? (id)@(row.remaining) : NSNull.null}];
    }
    return rows;
}

static void appendText(NSMutableAttributedString *text, NSString *value, NSFont *font, NSColor *color) {
    [text appendAttributedString:[[[NSAttributedString alloc] initWithString:value attributes:@{
        NSFontAttributeName: font, NSForegroundColorAttributeName: color
    }] autorelease]];
}

static void removeStatusItem(void) {
    if (statusItem == nil) return;
    [statusPopover close];
    [NSStatusBar.systemStatusBar removeStatusItem:statusItem];
    [statusItem release];
    statusItem = nil;
}

static void appendStatusLogo(NSMutableAttributedString *title, NSImage *logo) {
    NSSize size = logo.size;
    if (size.width <= 0 || size.height <= 0) return;
    CGFloat scale = statusIconSize / MAX(size.width, size.height);
    size = NSMakeSize(size.width * scale, size.height * scale);
    NSImage *icon = [NSImage imageWithSize:size flipped:NO drawingHandler:^BOOL(NSRect rect) {
        [logo drawInRect:rect];
        [NSColor.labelColor setFill];
        NSRectFillUsingOperation(rect, NSCompositingOperationSourceIn);
        return YES;
    }];
    NSTextAttachment *attachment = [[[NSTextAttachment alloc] init] autorelease];
    attachment.image = icon;
    attachment.bounds = NSMakeRect(0, -1, size.width, size.height);
    [title appendAttributedString:[NSAttributedString attributedStringWithAttachment:attachment]];
}

static void layoutStatusDetails(NSStatusBarButton *button) {
    statusModes.selectedSegment = usageMode ? 1 : 0;
    NSScreen *screen = button.window.screen ?: NSScreen.mainScreen;
    BOOL opening = !statusPopover.shown;
    CGFloat width = statusPopover.contentSize.width - 2 * detailsInset;
    if (opening) {
        CGFloat maxWidth = MAX(160, MIN(440, NSWidth(screen.visibleFrame) - 48));
        NSSize constraint = NSMakeSize(maxWidth, CGFLOAT_MAX);
        // Measure both tabs once so switching modes and live updates cannot shift the selector.
        width = 210;
        for (NSAttributedString *text in @[quotaText ?: detailsLabel.attributedStringValue,
                                           usageText ?: detailsLabel.attributedStringValue]) {
            statusDetails.attributedStringValue = text;
            width = MAX(width, [statusDetails sizeThatFits:constraint].width);
        }
        width = MIN(maxWidth, ceil(width));
    }
    statusDetails.attributedStringValue = detailsLabel.attributedStringValue;
    [statusDetails setAccessibilityLabel:detailsLabel.accessibilityLabel];
    CGFloat height = ceil([statusDetails sizeThatFits:NSMakeSize(width, CGFLOAT_MAX)].height);
    CGFloat viewport = MIN(height, MAX(80, MIN(420, NSHeight(screen.visibleFrame) - 100)));
    CGFloat contentWidth = width + 2 * detailsInset;
    CGFloat contentHeight = viewport + 42;
    statusScroll.frame = NSMakeRect(detailsInset, detailsInset, width, viewport);
    statusDetails.frame = NSMakeRect(0, 0, width, height);
    statusModes.frame = NSMakeRect(detailsInset, contentHeight - 31, width, 24);
    statusPopover.contentSize = NSMakeSize(contentWidth, contentHeight);
    if (opening) {
        NSPoint top = NSMakePoint(0, statusDetails.isFlipped ? 0 : MAX(0, height - viewport));
        [statusScroll.contentView scrollToPoint:top];
        [statusScroll reflectScrolledClipView:statusScroll.contentView];
    }
}

static void toggleStatusPopover(NSStatusBarButton *button) {
    if (statusPopover.shown) {
        [statusPopover performClose:button];
        return;
    }
    if (statusPopover == nil) {
        statusPopover = [[NSPopover alloc] init];
        statusPopover.behavior = NSPopoverBehaviorTransient;
        statusPopover.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
        NSViewController *controller = [[[NSViewController alloc] init] autorelease];
        controller.view = [[[NSView alloc] initWithFrame:NSZeroRect] autorelease];
        statusPopover.contentViewController = controller;
        statusModes = [NSSegmentedControl segmentedControlWithLabels:@[@"Limits", @"Sessions"]
            trackingMode:NSSegmentSwitchTrackingSelectOne target:statusActions action:@selector(selectMode:)];
        statusModes.segmentDistribution = NSSegmentDistributionFillEqually;
        [controller.view addSubview:statusModes];
        statusScroll = [[[NSScrollView alloc] initWithFrame:NSZeroRect] autorelease];
        statusScroll.drawsBackground = NO;
        statusScroll.hasVerticalScroller = YES;
        statusScroll.autohidesScrollers = YES;
        statusScroll.scrollerStyle = NSScrollerStyleOverlay;
        [controller.view addSubview:statusScroll];
        statusDetails = [NSTextField wrappingLabelWithString:@""];
        statusScroll.documentView = statusDetails;
    }
    layoutStatusDetails(button);
    [statusPopover showRelativeToRect:button.bounds ofView:button preferredEdge:NSRectEdgeMinY];
    if (usageMode) yapnesia_refresh_sessions();
    else yapnesia_expand_quota();
}

static void updateStatusItem(void) {
    if (statusItem == nil) {
        if (statusActions == nil) statusActions = [[YapnesiaStatusActions alloc] init];
        statusItem = [[NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength] retain];
        statusItem.visible = YES;
        statusItem.button.target = statusActions;
        statusItem.button.action = @selector(clickStatusItem:);
        [statusItem.button sendActionOn:NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp];
    }
    NSStatusBarButton *button = statusItem.button;
    if (placement.notched || leftWing.label.stringValue.length == 0) {
        // Keep Quit reachable without duplicating quota badges on notched displays.
        if (@available(macOS 11.0, *)) {
            button.image = [NSImage imageWithSystemSymbolName:@"chart.bar.fill" accessibilityDescription:nil];
        }
        button.title = button.image == nil ? @"Y" : @"";
        button.imagePosition = button.image == nil ? NSNoImage : NSImageOnly;
        [button setAccessibilityLabel:@"Yapnesia Widget"];
        if (statusPopover.shown) layoutStatusDetails(button);
        return;
    }
    button.image = nil;
    button.imagePosition = NSNoImage;
    NSMutableAttributedString *title = [[[NSMutableAttributedString alloc] init] autorelease];
    NSMutableArray<NSString *> *labels = [NSMutableArray arrayWithCapacity:2];
    NSFont *font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightMedium];
    NSColor *textColor = NSColor.labelColor;
    BOOL rates = usageMode && !widgetIdle;
    for (NSUInteger i = 0; i < 2; i++) {
        QuotaBadge badge = quotaBadges[i];
        if (badge.period.length == 0) continue;
        NSFont *numberFont = [NSFont monospacedSystemFontOfSize:i == 0 ? 13 : 12
            weight:i == 0 ? NSFontWeightSemibold : NSFontWeightMedium];
        if (title.length) appendText(title, @"  ", font, textColor);
        NSString *mark = badge.mark ?: @"";
        NSImage *logo = brands[mark][@"logo"];
        if (logo != nil) {
            appendStatusLogo(title, logo);
            appendText(title, @" ", font, textColor);
        } else if (mark.length) {
            appendText(title, [mark stringByAppendingString:@" "], font, textColor);
        }
        if (rates) {
            NSString *rate = usageTotals[mark] ?: @"—";
            appendText(title, rate, numberFont, textColor);
            appendText(title, @" tk/h", font, textColor);
        } else if (badge.activityOnly) {
            appendText(title, badge.period, font, textColor);
        } else {
            NSColor *color = badge.remaining <= 10 ? NSColor.systemRedColor : badge.remaining <= 30
                ? NSColor.systemYellowColor : textColor;
            appendText(title, [NSString stringWithFormat:@"%.0f%%", badge.remaining], numberFont, color);
            appendText(title, [@" " stringByAppendingString:badge.period], font, textColor);
        }
        [labels addObject:(i == 0 ? leftWing.label : rightWing.label).accessibilityLabel ?: badge.period];
    }
    button.attributedTitle = title;
    [button setAccessibilityLabel:[labels componentsJoinedByString:@"; "]];
    if (statusPopover.shown) layoutStatusDetails(button);
}

static void appendDetailSection(NSMutableAttributedString *text, NSString *heading, NSFont *font, NSColor *color) {
    if (text.length != 0) appendText(text, @"\n", font, color);
    NSUInteger start = text.length;
    appendText(text, heading, font, color);
    if (start != 0) {
        NSMutableParagraphStyle *paragraph = [[[NSMutableParagraphStyle alloc] init] autorelease];
        paragraph.paragraphSpacingBefore = 4;
        [text addAttribute:NSParagraphStyleAttributeName value:paragraph range:NSMakeRange(start, text.length - start)];
    }
}

static NSTextAttachment *detailGauge(double remaining, NSColor *color) {
    CGFloat fraction = MAX(0, MIN(1, remaining / 100));
    NSSize size = NSMakeSize(44, 3);
    NSImage *image = [NSImage imageWithSize:size flipped:NO drawingHandler:^BOOL(NSRect rect) {
        CGFloat radius = NSHeight(rect) / 2;
        [[NSColor.whiteColor colorWithAlphaComponent:0.16] setFill];
        [[NSBezierPath bezierPathWithRoundedRect:rect xRadius:radius yRadius:radius] fill];
        if (fraction > 0) {
            rect.size.width *= fraction;
            [color setFill];
            [[NSBezierPath bezierPathWithRoundedRect:rect xRadius:MIN(radius, NSWidth(rect)/2) yRadius:radius] fill];
        }
        return YES;
    }];
    NSTextAttachment *attachment = [[[NSTextAttachment alloc] init] autorelease];
    attachment.image = image;
    attachment.bounds = NSMakeRect(0, 2, size.width, size.height);
    return attachment;
}

static void appendDetails(NSMutableAttributedString *text, NSString *mark, NSArray<NSDictionary *> *rows, NSString *credits, BOOL stale) {
    NSFont *mono = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    NSFont *heading = [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightSemibold];
    NSColor *muted = [NSColor.whiteColor colorWithAlphaComponent:0.60];
    appendDetailSection(text, brands[mark][@"name"] ?: mark, heading, NSColor.whiteColor);
    if (rows.count == 0 && credits.length == 0) appendText(text, @" · quota unavailable", mono, muted);
    else if (stale) appendText(text, @" · last reading", mono, muted);
    BOOL grouped = NO;
    for (NSDictionary *row in rows) {
        NSString *group = row[@"group"];
        if (group.length) {
            appendText(text, [@"\n  " stringByAppendingString:group], mono, NSColor.whiteColor);
            grouped = YES;
        }
        id value = row[@"remaining"];
        BOOL known = value != NSNull.null;
        double remaining = known ? [value doubleValue] : 0;
        NSColor *color = known ? remainingColor(remaining, stale) : muted;
        appendText(text, [NSString stringWithFormat:grouped ? @"\n    %@ " : @"\n%@ ", row[@"period"]], mono, muted);
        [text appendAttributedString:[NSAttributedString attributedStringWithAttachment:detailGauge(remaining, color)]];
        NSString *number = known ? [NSString stringWithFormat:@" %3.0f%% left", remaining] : @"  —   left";
        appendText(text, number, mono, color);
        appendText(text, [NSString stringWithFormat:@"  %@", row[@"reset"]], mono, muted);
    }
    if (credits.length) appendText(text, [@"\n" stringByAppendingString:credits], mono, muted);
}

static void renderMode(void) {
    PanelWing *wings[2] = {&leftWing, &rightWing};
    for (NSUInteger i = 0; i < 2; i++) {
        QuotaBadge badge = quotaBadges[i];
        if (usageMode && !widgetIdle) {
            NSString *mark = badge.mark ?: @"";
            setWingValue(wings[i], mark, mark.length ? @"tk/h" : @"", 0, NO, usageTotals[mark] ?: @"—", NO);
        } else {
            setWingValue(wings[i], badge.mark ?: @"", badge.period ?: @"", badge.remaining, badge.stale, nil, badge.activityOnly);
        }
    }
    NSAttributedString *text = usageMode ? usageText : quotaText;
    if (text == nil) {
        NSString *message = usageMode ? @"Measuring session token usage…" : @"";
        text = [[[NSAttributedString alloc] initWithString:message attributes:@{
            NSFontAttributeName: detailsLabel.font, NSForegroundColorAttributeName: NSColor.whiteColor
        }] autorelease];
    }
    detailsLabel.attributedStringValue = text;
    [detailsLabel setAccessibilityLabel:[text.string stringByReplacingOccurrencesOfString:@"\uFFFC" withString:@""]];
    placePanel();
}

static void selectUsage(BOOL sessions) {
    if (usageMode == sessions) return;
    usageMode = sessions;
    if (usageMode) yapnesia_refresh_sessions();
    else yapnesia_expand_quota();
    renderMode();
}

static void toggleUsage(void) {
    expanded = YES;
    selectUsage(!usageMode);
}

static void updateQuotaBadge(NSUInteger i, NSString *mark, NSString *period, double remaining, BOOL stale, BOOL activityOnly) {
    [quotaBadges[i].mark release];
    [quotaBadges[i].period release];
    quotaBadges[i] = (QuotaBadge){[mark copy], [period copy], remaining, stale, activityOnly};
}

int yapnesia_quota_panel_prepare(void) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        if (NSScreen.screens.count == 0 || ![app setActivationPolicy:NSApplicationActivationPolicyAccessory]) return 0;
        brands = [[NSMutableDictionary alloc] init];
        return 1;
    }
}

void yapnesia_quota_panel_register_brand(const char *mark, const char *name, const char *logoSVG) {
    @autoreleasepool {
        NSString *key = [NSString stringWithUTF8String:mark];
        NSString *title = [NSString stringWithUTF8String:name];
        NSString *svg = [NSString stringWithUTF8String:logoSVG];
        NSImage *logo = [[[NSImage alloc] initWithData:[svg dataUsingEncoding:NSUTF8StringEncoding]] autorelease];
        if (logo.isValid) {
            logo.template = YES;
            brands[key] = @{@"name": title, @"logo": logo};
        } else {
            brands[key] = @{@"name": title};
        }
    }
}

void yapnesia_quota_panel_run(void) {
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
        badgePanels[0] = makeBadgePanel();
        badgePanels[1] = makeBadgePanel();
        notchBackdrop = [[[NSView alloc] initWithFrame:NSZeroRect] autorelease];
        notchBackdrop.wantsLayer = YES;
        notchShape = [CAShapeLayer layer];
        notchShape.fillColor = NSColor.blackColor.CGColor;
        notchShape.allowsEdgeAntialiasing = YES;
        [notchBackdrop.layer addSublayer:notchShape];
        [panel.contentView addSubview:notchBackdrop];
        [panel.contentView addSubview:makeWing(&leftWing, NO)];
        [panel.contentView addSubview:makeWing(&rightWing, YES)];
        NSView *body = [[[NSView alloc] initWithFrame:NSZeroRect] autorelease];
        body.hidden = YES;
        detailsLabel = [NSTextField wrappingLabelWithString:@""];
        detailsLabel.font = [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular];
        detailsLabel.textColor = NSColor.whiteColor;
        [body addSubview:detailsLabel];
        [panel.contentView addSubview:body];
        NSNotificationCenter *center = NSNotificationCenter.defaultCenter;
        id screenObserver = [center addObserverForName:NSApplicationDidChangeScreenParametersNotification
                                               object:nil queue:NSOperationQueue.mainQueue
                                           usingBlock:^(NSNotification *note) { placePanel(); }];
        placePanel();
        [NSApp run];
        [center removeObserver:screenObserver];
        hideNotchPanel();
        removeStatusItem();
        [statusPopover release];
        statusPopover = nil;
        statusModes = nil;
        statusScroll = nil;
        statusDetails = nil;
        [statusActions release];
        statusActions = nil;
        usageMode = widgetIdle = NO;
        placement = (YapnesiaWidgetPlacement){0};
        for (NSUInteger i = 0; i < 2; i++) {
            [badgePanels[i] close];
            [badgePanels[i] release];
            badgePanels[i] = nil;
            updateQuotaBadge(i, nil, nil, 0, NO, NO);
        }
        [quotaText release];
        quotaText = nil;
        [usageText release];
        usageText = nil;
        [usageTotals release];
        usageTotals = nil;
        [panel close];
        [panel release];
        panel = nil;
        leftWing = rightWing = (PanelWing){0};
        detailsLabel = nil;
        notchBackdrop = nil;
        notchShape = nil;
        [brands release];
        brands = nil;
    }
}

void yapnesia_quota_panel_update(YapnesiaQuotaWing left, YapnesiaQuotaWing right,
                            const YapnesiaQuotaSection *sections, int count,
                            const YapnesiaQuotaDetail *details, const char *budget, int idle) {
    @autoreleasepool {
        NSString *leftMark = [NSString stringWithUTF8String:left.mark] ?: @"";
        NSString *leftPeriod = [NSString stringWithUTF8String:left.period] ?: @"";
        NSString *rightMark = [NSString stringWithUTF8String:right.mark] ?: @"";
        NSString *rightPeriod = [NSString stringWithUTF8String:right.period] ?: @"";
        // Copy the quota sections before dispatch; Go frees the strings on return.
        NSMutableArray<NSDictionary *> *overview = [NSMutableArray arrayWithCapacity:count];
        for (int i = 0; i < count; i++) {
            YapnesiaQuotaSection section = sections[i];
            [overview addObject:@{@"mark": [NSString stringWithUTF8String:section.mark] ?: @"",
                                  @"credits": [NSString stringWithUTF8String:section.resetCredits] ?: @"",
                                  @"stale": @(section.stale),
                                  @"rows": section.count ? decodeDetails(details + section.start, section.count) : @[]}];
        }
        double leftRemaining = left.remaining, rightRemaining = right.remaining;
        BOOL leftStale = left.stale, rightStale = right.stale;
        BOOL leftActivityOnly = left.activityOnly, rightActivityOnly = right.activityOnly;
        NSString *budgetLine = [NSString stringWithUTF8String:budget] ?: @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            if (panel == nil) return;
            updateQuotaBadge(0, leftMark, leftPeriod, leftRemaining, leftStale, leftActivityOnly);
            updateQuotaBadge(1, rightMark, rightPeriod, rightRemaining, rightStale, rightActivityOnly);
            widgetIdle = idle != 0;
            NSMutableAttributedString *text = [[[NSMutableAttributedString alloc] init] autorelease];
            if (widgetIdle) {
                appendText(text, @"No active harnesses", detailsLabel.font, [NSColor.whiteColor colorWithAlphaComponent:0.60]);
            }
            for (NSDictionary *section in overview) {
                appendDetails(text, section[@"mark"], section[@"rows"], section[@"credits"], [section[@"stale"] boolValue]);
            }
            if (text.length == 0 && (leftActivityOnly || rightActivityOnly)) {
                appendText(text, @"No account quotas available", detailsLabel.font, NSColor.whiteColor);
            }
            if (budgetLine.length) {
                appendDetailSection(text, budgetLine, [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular],
                    [NSColor.whiteColor colorWithAlphaComponent:0.60]);
            }
            [quotaText release];
            quotaText = [text copy];
            renderMode();
        });
    }
}

void yapnesia_quota_panel_update_usage(const YapnesiaSessionRate *rows, int count,
                                  const YapnesiaUsageTotal *totals, int providerCount, int failed) {
    @autoreleasepool {
        NSMutableArray<NSDictionary *> *entries = [NSMutableArray arrayWithCapacity:count];
        for (int i = 0; i < count; i++) {
            [entries addObject:@{@"mark": [NSString stringWithUTF8String:rows[i].mark] ?: @"",
                                @"title": [NSString stringWithUTF8String:rows[i].title] ?: @"",
                                @"number": [NSString stringWithUTF8String:rows[i].number] ?: @"—",
                                @"fill": @(rows[i].fill)}];
        }
        NSMutableDictionary *summary = [NSMutableDictionary dictionaryWithCapacity:providerCount];
        for (int i = 0; i < providerCount; i++) {
            NSString *mark = [NSString stringWithUTF8String:totals[i].mark];
            if (mark != nil) summary[mark] = [NSString stringWithUTF8String:totals[i].number];
        }
        dispatch_async(dispatch_get_main_queue(), ^{
            if (panel == nil) return;
            NSFont *font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
            NSColor *muted = [NSColor.whiteColor colorWithAlphaComponent:0.60];
            NSMutableAttributedString *text = [[[NSMutableAttributedString alloc] init] autorelease];
            appendText(text, @"Session activity · last 5 min", [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightSemibold], NSColor.whiteColor);
            for (NSDictionary *row in entries) {
                NSString *name = row[@"title"];
                NSString *mark = row[@"mark"];
                if (mark.length) appendText(text, [NSString stringWithFormat:@"\n%@ ", mark], font, muted);
                else appendText(text, @"\n", font, muted);
                appendText(text, name, font, NSColor.whiteColor);
                NSUInteger glyphs = [name lengthOfBytesUsingEncoding:NSUTF32LittleEndianStringEncoding] / 4;
                NSString *space = [@"" stringByPaddingToLength:1 + (glyphs < 27 ? 27 - glyphs : 0) withString:@" " startingAtIndex:0];
                appendText(text, space, font, muted);
                BOOL known = ![row[@"number"] isEqualToString:@"—"];
                NSColor *color = known ? NSColor.systemOrangeColor : muted;
                NSString *number = row[@"number"];
                NSString *rate = [NSString stringWithFormat:@"%@%@", number, known ? @" tk/h" : @"     "];
                NSString *padding = [@"" stringByPaddingToLength:number.length < 6 ? 6 - number.length : 0 withString:@" " startingAtIndex:0];
                appendText(text, [NSString stringWithFormat:@"%@%@ ", padding, rate], font, color);
                [text appendAttributedString:[NSAttributedString attributedStringWithAttachment:detailGauge([row[@"fill"] doubleValue], color)]];
            }
            if (failed) {
                appendText(text, entries.count ? @"\nSession usage incomplete" : @"\nSession usage unavailable", font, muted);
            } else if (entries.count == 0) {
                appendText(text, @"\nNo recent sessions", font, muted);
            }
            [usageText release];
            usageText = [text copy];
            [usageTotals release];
            usageTotals = [summary copy];
        });
    }
}

void yapnesia_quota_panel_stop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp stop:nil];
        // stop: takes effect after the next AppKit event.
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                          location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0
                                           context:nil subtype:0 data1:0 data2:0] atStart:YES];
    });
}
