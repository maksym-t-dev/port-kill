//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <Carbon/Carbon.h>
#import <QuartzCore/QuartzCore.h>
#include <stdlib.h>
#include <string.h>
#include "cocoa_darwin.h"

static const CGFloat kPopoverWidth = 520.0;
static const CGFloat kPopoverHeight = 580.0;
static const CGFloat kPopoverCollapsedHeight = 50.0;
static const CGFloat kPopoverCornerRadius = 12.0;
static const CGFloat kPopoverMargin = 8.0;
static const CGFloat kPopoverTopGap = 6.0;
static const OSType kHotkeySignature = 'PKIL';
static const UInt32 kHotkeyID = 1;

static NSString *const kBridgeInitScript =
    @"(function() {"
    @"  if (window.__pkBridgeReady) return;"
    @"  function defineImmutable(name, value) {"
    @"    Object.defineProperty(window, name, {"
    @"      value: value,"
    @"      writable: false,"
    @"      configurable: false"
    @"    });"
    @"  }"
    @"  defineImmutable('__pkBridgeReady', true);"
    @"  let nextId = 1;"
    @"  const pending = new Map();"
    @"  function invoke(method, args) {"
    @"    return new Promise(function(resolve, reject) {"
    @"      const id = nextId++;"
    @"      pending.set(id, { resolve: resolve, reject: reject });"
    @"      window.webkit.messageHandlers.portkill.postMessage({"
    @"        id: id,"
    @"        method: method,"
    @"        args: args"
    @"      });"
    @"    });"
    @"  }"
    @"  defineImmutable('__pkResolve', function(id, value) {"
    @"    const entry = pending.get(id);"
    @"    if (!entry) return;"
    @"    pending.delete(id);"
    @"    entry.resolve(value);"
    @"  });"
    @"  defineImmutable('__pkReject', function(id, message) {"
    @"    const entry = pending.get(id);"
    @"    if (!entry) return;"
    @"    pending.delete(id);"
    @"    entry.reject(new Error(message || 'bridge error'));"
    @"  });"
    @"  defineImmutable('pkListPorts', function(tab) { return invoke('pkListPorts', [tab]); });"
    @"  defineImmutable('pkKillPort', function(pid, tree, confirmSensitive) { return invoke('pkKillPort', [pid, tree, Boolean(confirmSensitive)]); });"
    @"  defineImmutable('pkGetSettings', function() { return invoke('pkGetSettings', []); });"
    @"  defineImmutable('pkSaveSettings', function(req) { return invoke('pkSaveSettings', [req]); });"
    @"  defineImmutable('pkGetAppInfo', function() { return invoke('pkGetAppInfo', []); });"
    @"  defineImmutable('pkOpenTUI', function() { return invoke('pkOpenTUI', []); });"
    @"  defineImmutable('pkHideWindow', function() { return invoke('pkHideWindow', []); });"
    @"  defineImmutable('pkSetPinned', function(pinned) { return invoke('pkSetPinned', [Boolean(pinned)]); });"
    @"  defineImmutable('pkSetCollapsed', function(collapsed) { return invoke('pkSetCollapsed', [Boolean(collapsed)]); });"
    @"  defineImmutable('pkStartDrag', function() { return invoke('pkStartDrag', []); });"
    @"  defineImmutable('pkOpenURL', function(url) { return invoke('pkOpenURL', [url]); });"
    @"  defineImmutable('pkOpenFolder', function(dir) { return invoke('pkOpenFolder', [dir]); });"
    @"})();";

@interface PKPanel : NSPanel
@end

@implementation PKPanel
- (BOOL)canBecomeKeyWindow {
    return YES;
}
- (BOOL)canBecomeMainWindow {
    return YES;
}
@end

@interface PKHostObj : NSObject <NSWindowDelegate, WKScriptMessageHandler, WKNavigationDelegate, WKUIDelegate>
@property (nonatomic, strong) PKPanel *panel;
@property (nonatomic, strong) WKWebView *webView;
@property (nonatomic, strong) NSStatusItem *statusItem;
@property (nonatomic, strong) NSMenu *contextMenu;
@property (nonatomic, strong) NSMenuItem *autostartItem;
@property (nonatomic, assign) EventHotKeyRef hotKeyRef;
@property (nonatomic, assign) EventHandlerRef hotKeyHandlerRef;
@property (nonatomic, assign) BOOL pinned;
@property (nonatomic, assign) BOOL collapsed;
@property (nonatomic, assign) BOOL userMoved;
@property (nonatomic, assign) BOOL initialLoadDone;
@property (nonatomic, assign) BOOL destroyed;
@end

static OSStatus pkCarbonHotKeyHandler(EventHandlerCallRef nextHandler, EventRef theEvent, void *userData) {
    (void)nextHandler;
    (void)userData;
    EventHotKeyID hkID;
    OSStatus err = GetEventParameter(
        theEvent,
        kEventParamDirectObject,
        typeEventHotKeyID,
        NULL,
        sizeof(EventHotKeyID),
        NULL,
        &hkID
    );
    if (err == noErr && hkID.signature == kHotkeySignature && hkID.id == kHotkeyID) {
        pkGoOnHotkeyPressed();
    }
    return noErr;
}

@implementation PKHostObj

- (void)setupMainMenu {
    NSMenu *mainMenu = [[NSMenu alloc] initWithTitle:@""];

    NSMenuItem *appMenuItem = [[NSMenuItem alloc] initWithTitle:@"" action:nil keyEquivalent:@""];
    [mainMenu addItem:appMenuItem];
    NSMenu *appMenu = [[NSMenu alloc] initWithTitle:@"PortKill"];
    [appMenu addItemWithTitle:@"Quit PortKill" action:@selector(onMenuQuit:) keyEquivalent:@"q"];
    [appMenuItem setSubmenu:appMenu];

    // Standard Edit menu enables Cmd+C / Cmd+V / Cmd+X / Cmd+A / Cmd+Z in WKWebView inputs.
    NSMenuItem *editMenuItem = [[NSMenuItem alloc] initWithTitle:@"Edit" action:nil keyEquivalent:@""];
    [mainMenu addItem:editMenuItem];
    NSMenu *editMenu = [[NSMenu alloc] initWithTitle:@"Edit"];
    [editMenu addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
    [editMenu addItemWithTitle:@"Redo" action:@selector(redo:) keyEquivalent:@"Z"];
    [editMenu addItem:[NSMenuItem separatorItem]];
    [editMenu addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
    [editMenu addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
    [editMenu addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
    [editMenu addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
    [editMenuItem setSubmenu:editMenu];

    [NSApp setMainMenu:mainMenu];
}

- (void)setupStatusItemWithIcon:(NSData *)iconData initialAutostart:(BOOL)autostart {
    self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength];
    NSStatusBarButton *button = self.statusItem.button;
    if (button) {
        if (iconData && iconData.length > 0) {
            NSImage *img = [[NSImage alloc] initWithData:iconData];
            if (img) {
                img.size = NSMakeSize(18.0, 18.0);
                img.template = NO;
                button.image = img;
            }
        }
        if (!button.image) {
            button.title = @"PK";
        }
        button.toolTip = @"PortKill — Local Port Manager";
        button.target = self;
        button.action = @selector(onStatusBarClicked:);
        [button sendActionOn:(NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp)];
    }

    NSMenu *menu = [[NSMenu alloc] initWithTitle:@"PortKill"];

    NSMenuItem *openItem = [[NSMenuItem alloc] initWithTitle:@"Open PortKill"
                                                      action:@selector(onMenuOpen:)
                                               keyEquivalent:@""];
    openItem.target = self;
    [menu addItem:openItem];

    NSMenuItem *tuiItem = [[NSMenuItem alloc] initWithTitle:@"Open Terminal TUI"
                                                     action:@selector(onMenuOpenTUI:)
                                              keyEquivalent:@""];
    tuiItem.target = self;
    [menu addItem:tuiItem];

    NSMenuItem *autoItem = [[NSMenuItem alloc] initWithTitle:@"Autostart with macOS"
                                                      action:@selector(onMenuToggleAutostart:)
                                               keyEquivalent:@""];
    autoItem.target = self;
    autoItem.state = autostart ? NSControlStateValueOn : NSControlStateValueOff;
    [menu addItem:autoItem];
    self.autostartItem = autoItem;

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *quitItem = [[NSMenuItem alloc] initWithTitle:@"Quit"
                                                      action:@selector(onMenuQuit:)
                                               keyEquivalent:@""];
    quitItem.target = self;
    [menu addItem:quitItem];

    self.contextMenu = menu;
}

- (void)setupPanelWithHTML:(NSString *)html {
    NSRect frame = NSMakeRect(0, 0, kPopoverWidth, kPopoverHeight);
    NSWindowStyleMask style = NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel;

    PKPanel *panel = [[PKPanel alloc] initWithContentRect:frame
                                                styleMask:style
                                                  backing:NSBackingStoreBuffered
                                                    defer:NO];
    panel.level = NSStatusWindowLevel;
    panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
                               NSWindowCollectionBehaviorFullScreenAuxiliary |
                               NSWindowCollectionBehaviorTransient;
    panel.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
    panel.opaque = NO;
    panel.backgroundColor = [NSColor clearColor];
    panel.hasShadow = YES;
    panel.hidesOnDeactivate = NO;
    panel.releasedWhenClosed = NO;
    panel.delegate = self;

    NSView *container = [[NSView alloc] initWithFrame:frame];
    container.wantsLayer = YES;
    container.layer.cornerRadius = kPopoverCornerRadius;
    container.layer.masksToBounds = YES;
    container.layer.backgroundColor = [NSColor colorWithRed:0.102 green:0.106 blue:0.149 alpha:1.0].CGColor;
    panel.contentView = container;

    WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
    config.preferences.javaScriptCanOpenWindowsAutomatically = NO;
    WKUserContentController *ucc = [[WKUserContentController alloc] init];
    WKUserScript *script = [[WKUserScript alloc] initWithSource:kBridgeInitScript
                                                  injectionTime:WKUserScriptInjectionTimeAtDocumentStart
                                               forMainFrameOnly:YES];
    [ucc addUserScript:script];
    [ucc addScriptMessageHandler:self name:@"portkill"];
    config.userContentController = ucc;

    WKWebView *webView = [[WKWebView alloc] initWithFrame:container.bounds configuration:config];
    webView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    webView.navigationDelegate = self;
    webView.UIDelegate = self;
    @try {
        [webView setValue:@NO forKey:@"drawsBackground"];
    } @catch (NSException *ignored) {
    }

    self.initialLoadDone = NO;
    [container addSubview:webView];
    [webView loadHTMLString:(html ?: @"") baseURL:nil];

    self.panel = panel;
    self.webView = webView;
}

- (void)positionNearTray {
    if (!self.panel) return;

    NSScreen *targetScreen = nil;
    NSRect anchorRect = NSZeroRect;
    BOOL hasAnchor = NO;

    NSStatusBarButton *button = self.statusItem.button;
    if (button && button.window) {
        NSRect btnFrame = button.window.frame;
        if (btnFrame.size.width > 0 && btnFrame.size.height > 0) {
            anchorRect = btnFrame;
            hasAnchor = YES;
            targetScreen = button.window.screen;
        }
    }

    if (!targetScreen) {
        NSPoint mouseLoc = [NSEvent mouseLocation];
        for (NSScreen *screen in [NSScreen screens]) {
            if (NSPointInRect(mouseLoc, screen.frame)) {
                targetScreen = screen;
                break;
            }
        }
    }
    if (!targetScreen) {
        targetScreen = [NSScreen mainScreen];
    }
    if (!targetScreen) {
        return;
    }

    NSRect vis = targetScreen.visibleFrame;
    CGFloat width = kPopoverWidth;
    CGFloat height = self.collapsed ? kPopoverCollapsedHeight : kPopoverHeight;

    CGFloat maxW = vis.size.width - 2.0 * kPopoverMargin;
    CGFloat maxH = vis.size.height - 2.0 * kPopoverMargin;
    if (maxW > 0 && width > maxW) width = maxW;
    if (maxH > 0 && height > maxH) height = maxH;

    CGFloat x;
    if (hasAnchor) {
        x = NSMidX(anchorRect) - (width / 2.0);
    } else {
        x = NSMaxX(vis) - width - 12.0;
    }

    CGFloat minX = NSMinX(vis) + kPopoverMargin;
    CGFloat maxX = NSMaxX(vis) - width - kPopoverMargin;
    if (x < minX) x = minX;
    if (x > maxX) x = maxX;

    CGFloat y = NSMaxY(vis) - height - kPopoverTopGap;
    CGFloat minY = NSMinY(vis) + kPopoverMargin;
    if (y < minY) y = minY;

    [self.panel setFrame:NSMakeRect(floor(x), floor(y), floor(width), floor(height)) display:YES];
}

- (void)onStatusBarClicked:(id)sender {
    (void)sender;
    NSEvent *event = [NSApp currentEvent];
    BOOL isRightClick = (event && (event.type == NSEventTypeRightMouseUp ||
                                   (event.modifierFlags & NSEventModifierFlagControl) != 0));
    if (isRightClick) {
        self.statusItem.menu = self.contextMenu;
        [self.statusItem.button performClick:nil];
        self.statusItem.menu = nil;
        return;
    }
    pkGoOnTrayLeftClick();
}

- (void)onMenuOpen:(id)sender {
    (void)sender;
    pkGoOnMenuOpen();
}

- (void)onMenuOpenTUI:(id)sender {
    (void)sender;
    pkGoOnMenuOpenTUI();
}

- (void)onMenuToggleAutostart:(id)sender {
    (void)sender;
    BOOL next = (self.autostartItem.state != NSControlStateValueOn);
    pkGoOnMenuToggleAutostart(next ? 1 : 0);
}

- (void)onMenuQuit:(id)sender {
    (void)sender;
    pkGoOnMenuQuit();
}

#pragma mark - NSWindowDelegate

- (void)windowDidResignKey:(NSNotification *)notification {
    (void)notification;
    if (!self.destroyed) {
        pkGoOnWindowResignKey();
    }
}

#pragma mark - WKUIDelegate

- (WKWebView *)webView:(WKWebView *)webView
createWebViewWithConfiguration:(WKWebViewConfiguration *)configuration
           forNavigationAction:(WKNavigationAction *)navigationAction
                windowFeatures:(WKWindowFeatures *)windowFeatures {
    (void)webView;
    (void)configuration;
    (void)navigationAction;
    (void)windowFeatures;
    return nil;
}

#pragma mark - WKNavigationDelegate

- (void)webView:(WKWebView *)webView
decidePolicyForNavigationAction:(WKNavigationAction *)navigationAction
decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler {
    (void)webView;
    NSURL *url = navigationAction.request.URL;
    BOOL isInitialAboutBlank =
        navigationAction.targetFrame != nil &&
        navigationAction.targetFrame.isMainFrame &&
        navigationAction.navigationType == WKNavigationTypeOther &&
        !self.initialLoadDone &&
        (!url || [url.absoluteString isEqualToString:@"about:blank"]);
    if (isInitialAboutBlank) {
        decisionHandler(WKNavigationActionPolicyAllow);
        return;
    }
    decisionHandler(WKNavigationActionPolicyCancel);
}

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation {
    (void)webView;
    (void)navigation;
    self.initialLoadDone = YES;
}

#pragma mark - WKScriptMessageHandler

- (void)userContentController:(WKUserContentController *)userContentController
      didReceiveScriptMessage:(WKScriptMessage *)message {
    (void)userContentController;
    if (!message.frameInfo.isMainFrame) return;
    if (![message.name isEqualToString:@"portkill"]) return;
    if (![message.body isKindOfClass:[NSDictionary class]]) return;

    NSDictionary *dict = (NSDictionary *)message.body;
    NSNumber *reqIDNum = dict[@"id"];
    NSString *method = dict[@"method"];
    id args = dict[@"args"];

    if (![reqIDNum isKindOfClass:[NSNumber class]] ||
        CFGetTypeID((__bridge CFTypeRef)reqIDNum) == CFBooleanGetTypeID()) {
        return;
    }
    if (![method isKindOfClass:[NSString class]] || method.length == 0 || method.length > 64) {
        return;
    }
    if (args != nil && ![args isKindOfClass:[NSArray class]]) {
        return;
    }

    NSString *argsJSON = @"[]";
    if (args != nil) {
        if (![NSJSONSerialization isValidJSONObject:args]) {
            return;
        }
        NSError *err = nil;
        NSData *jsonData = [NSJSONSerialization dataWithJSONObject:args options:0 error:&err];
        if (!jsonData || err || jsonData.length > 65536) {
            return;
        }
        NSString *s = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
        if (!s) {
            return;
        }
        argsJSON = s;
    }

    const char *methodUTF8 = [method UTF8String];
    const char *argsUTF8 = [argsJSON UTF8String];
    if (!methodUTF8 || !argsUTF8) {
        return;
    }

    pkGoOnJSMessage([reqIDNum longLongValue], (char *)methodUTF8, (char *)argsUTF8);
}

@end

static void runOnMainAsync(dispatch_block_t block) {
    if ([NSThread isMainThread]) {
        block();
    } else {
        dispatch_async(dispatch_get_main_queue(), block);
    }
}

PKHost *pk_host_create(const char *html, const void *icon_png, int icon_len, int initial_autostart) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];

        PKHostObj *obj = [[PKHostObj alloc] init];
        [obj setupMainMenu];

        NSData *iconData = nil;
        if (icon_png != NULL && icon_len > 0) {
            iconData = [NSData dataWithBytes:icon_png length:(NSUInteger)icon_len];
        }
        [obj setupStatusItemWithIcon:iconData initialAutostart:(initial_autostart != 0)];

        NSString *htmlStr = html ? [NSString stringWithUTF8String:html] : @"";
        [obj setupPanelWithHTML:htmlStr];

        return (PKHost *)CFBridgingRetain(obj);
    }
}

void pk_host_run(PKHost *host) {
    (void)host;
    @autoreleasepool {
        [NSApp finishLaunching];
        [NSApp run];
    }
}

void pk_host_quit(PKHost *host) {
    if (!host) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    runOnMainAsync(^{
        obj.destroyed = YES;
        if (obj.hotKeyRef != NULL) {
            UnregisterEventHotKey(obj.hotKeyRef);
            obj.hotKeyRef = NULL;
        }
        if (obj.panel) {
            [obj.panel orderOut:nil];
        }
        if (obj.statusItem) {
            [[NSStatusBar systemStatusBar] removeStatusItem:obj.statusItem];
            obj.statusItem = nil;
        }
        [NSApp stop:nil];
        // Post a dummy event so [NSApp run] wakes up and exits immediately.
        NSEvent *ev = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                         location:NSZeroPoint
                                    modifierFlags:0
                                        timestamp:0
                                     windowNumber:0
                                          context:nil
                                          subtype:0
                                            data1:0
                                            data2:0];
        if (ev) {
            [NSApp postEvent:ev atStart:YES];
        }
    });
}

void pk_host_destroy(PKHost *host) {
    if (!host) return;
    PKHostObj *obj = (__bridge_transfer PKHostObj *)host;
    obj.destroyed = YES;
    dispatch_block_t cleanup = ^{
        obj.destroyed = YES;
        if (obj.hotKeyRef != NULL) {
            UnregisterEventHotKey(obj.hotKeyRef);
            obj.hotKeyRef = NULL;
        }
        if (obj.hotKeyHandlerRef != NULL) {
            RemoveEventHandler(obj.hotKeyHandlerRef);
            obj.hotKeyHandlerRef = NULL;
        }
        if (obj.webView) {
            [obj.webView.configuration.userContentController removeScriptMessageHandlerForName:@"portkill"];
            obj.webView.navigationDelegate = nil;
            obj.webView.UIDelegate = nil;
            obj.webView = nil;
        }
        if (obj.panel) {
            obj.panel.delegate = nil;
            [obj.panel close];
            obj.panel = nil;
        }
        if (obj.statusItem) {
            [[NSStatusBar systemStatusBar] removeStatusItem:obj.statusItem];
            obj.statusItem = nil;
        }
    };
    if ([NSThread isMainThread]) {
        cleanup();
    } else {
        dispatch_async(dispatch_get_main_queue(), cleanup);
    }
}

void pk_host_show(PKHost *host) {
    if (!host) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    runOnMainAsync(^{
        if (obj.destroyed || !obj.panel) return;
        if (!obj.pinned || !obj.userMoved) {
            [obj positionNearTray];
        }
        [NSApp activateIgnoringOtherApps:YES];
        [obj.panel makeKeyAndOrderFront:nil];
        if (obj.webView) {
            [obj.panel makeFirstResponder:obj.webView];
            [obj.webView evaluateJavaScript:@"window.dispatchEvent(new CustomEvent('portkill:shown'))"
                          completionHandler:nil];
        }
    });
}

void pk_host_hide(PKHost *host) {
    if (!host) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    runOnMainAsync(^{
        if (obj.destroyed || !obj.panel) return;
        [obj.panel orderOut:nil];
        if (obj.webView) {
            [obj.webView evaluateJavaScript:@"window.dispatchEvent(new CustomEvent('portkill:hidden'))"
                          completionHandler:nil];
        }
    });
}

void pk_host_set_pinned(PKHost *host, int pinned) {
    if (!host) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    BOOL isPinned = (pinned != 0);
    runOnMainAsync(^{
        if (obj.destroyed || !obj.panel) return;
        obj.pinned = isPinned;
        if (!isPinned) {
            obj.userMoved = NO;
        }
        obj.panel.level = NSStatusWindowLevel;
        if (isPinned) {
            [obj.panel orderFrontRegardless];
        }
    });
}

void pk_host_set_collapsed(PKHost *host, int collapsed) {
    if (!host) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    BOOL isCollapsed = (collapsed != 0);
    runOnMainAsync(^{
        if (obj.destroyed || !obj.panel) return;
        obj.collapsed = isCollapsed;

        NSRect frame = obj.panel.frame;
        CGFloat topY = NSMaxY(frame);
        CGFloat targetHeight = isCollapsed ? kPopoverCollapsedHeight : kPopoverHeight;

        NSScreen *screen = obj.panel.screen ?: [NSScreen mainScreen];
        CGFloat newY = topY - targetHeight;
        if (screen) {
            NSRect vis = screen.visibleFrame;
            CGFloat maxH = vis.size.height - 2.0 * kPopoverMargin;
            if (!isCollapsed && maxH > 0 && targetHeight > maxH) {
                targetHeight = maxH;
            }
            newY = topY - targetHeight;
            CGFloat minY = NSMinY(vis) + kPopoverMargin;
            if (newY < minY) {
                newY = minY;
            }
        }

        NSRect nextFrame = NSMakeRect(frame.origin.x, floor(newY), frame.size.width, floor(targetHeight));
        [obj.panel setFrame:nextFrame display:YES animate:YES];
    });
}

void pk_host_start_drag(PKHost *host) {
    if (!host) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    runOnMainAsync(^{
        if (obj.destroyed || !obj.panel) return;
        NSEvent *ev = [NSApp currentEvent];
        if (ev && (ev.type == NSEventTypeLeftMouseDown || ev.type == NSEventTypeLeftMouseDragged)) {
            obj.userMoved = YES;
            [obj.panel performWindowDragWithEvent:ev];
        }
    });
}

void pk_host_eval_js(PKHost *host, const char *js) {
    if (!host || !js) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    NSString *script = [NSString stringWithUTF8String:js];
    if (!script) return;
    runOnMainAsync(^{
        if (obj.destroyed || !obj.webView) return;
        [obj.webView evaluateJavaScript:script completionHandler:nil];
    });
}

void pk_host_set_tooltip(PKHost *host, const char *tooltip) {
    if (!host || !tooltip) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    NSString *tip = [NSString stringWithUTF8String:tooltip];
    if (!tip) return;
    runOnMainAsync(^{
        if (obj.destroyed || !obj.statusItem || !obj.statusItem.button) return;
        obj.statusItem.button.toolTip = tip;
    });
}

void pk_host_set_autostart_checked(PKHost *host, int checked) {
    if (!host) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    runOnMainAsync(^{
        if (obj.destroyed || !obj.autostartItem) return;
        obj.autostartItem.state = checked ? NSControlStateValueOn : NSControlStateValueOff;
    });
}

int pk_host_register_hotkey(PKHost *host, uint32_t key_code, uint32_t modifiers) {
    if (!host) return -1;
    PKHostObj *obj = (__bridge PKHostObj *)host;

    __block OSStatus status = noErr;
    dispatch_block_t work = ^{
        if (obj.destroyed) {
            status = -1;
            return;
        }
        if (obj.hotKeyHandlerRef == NULL) {
            EventTypeSpec eventType;
            eventType.eventClass = kEventClassKeyboard;
            eventType.eventKind = kEventHotKeyPressed;
            EventHandlerRef handlerRef = NULL;
            OSStatus hErr = InstallApplicationEventHandler(
                NewEventHandlerUPP(pkCarbonHotKeyHandler),
                1,
                &eventType,
                NULL,
                &handlerRef
            );
            if (hErr != noErr) {
                status = hErr;
                return;
            }
            obj.hotKeyHandlerRef = handlerRef;
        }

        if (obj.hotKeyRef != NULL) {
            UnregisterEventHotKey(obj.hotKeyRef);
            obj.hotKeyRef = NULL;
        }

        EventHotKeyID hkID;
        hkID.signature = kHotkeySignature;
        hkID.id = kHotkeyID;

        EventHotKeyRef hkRef = NULL;
        status = RegisterEventHotKey(
            (UInt32)key_code,
            (UInt32)modifiers,
            hkID,
            GetApplicationEventTarget(),
            0,
            &hkRef
        );
        if (status == noErr) {
            obj.hotKeyRef = hkRef;
        }
    };

    if ([NSThread isMainThread]) {
        work();
    } else {
        dispatch_sync(dispatch_get_main_queue(), work);
    }
    return (int)status;
}

void pk_host_unregister_hotkey(PKHost *host) {
    if (!host) return;
    PKHostObj *obj = (__bridge PKHostObj *)host;
    runOnMainAsync(^{
        if (obj.hotKeyRef != NULL) {
            UnregisterEventHotKey(obj.hotKeyRef);
            obj.hotKeyRef = NULL;
        }
    });
}
