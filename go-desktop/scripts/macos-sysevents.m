// Plays the system to the app under test, so the run can show it a dark desktop,
// Reduce Motion, Increase Contrast, a 1x display, and sleep and wake without
// touching the settings of the Mac it runs on. scripts/macos-e2e loads it into
// its own copy of the app (DYLD_INSERT_LIBRARIES); nothing ships it.
//
//   notifyutil -p aghub-ms2.<pid>.<command>
//
// Only the last step is the real one: AppKit's own notifications and answers,
// which the app reads as it would after System Settings changed them.
#import <AppKit/AppKit.h>
#import <notify.h>
#import <objc/runtime.h>

static BOOL reduceMotion, moreContrast;
static CGFloat backing;
// The desktop's appearance shows only while the app has not asked for its own.
static NSAppearance *desktop, *asked;
static void (*setAppearance)(id, SEL, NSAppearance *);

static void turn(NSAppearanceName name) {
  desktop = [NSAppearance appearanceNamed:name];
  if (!asked) setAppearance(NSApp, @selector(setAppearance:), desktop);
}

static void answer(Class c, SEL s, id block) {
  method_setImplementation(class_getInstanceMethod(c, s), imp_implementationWithBlock(block));
}

static void workspacePost(NSString *name) {
  [NSWorkspace.sharedWorkspace.notificationCenter postNotificationName:name object:NSWorkspace.sharedWorkspace];
}

static void display(CGFloat scale) {
  backing = scale;
  for (NSWindow *w in NSApp.windows) {
    NSMutableArray<NSView *> *views = [NSMutableArray arrayWithObject:w.contentView ?: [NSView new]];
    while (views.count) {
      NSView *v = views.lastObject;
      [views removeLastObject];
      [views addObjectsFromArray:v.subviews];
      [v viewDidChangeBackingProperties];
    }
  }
}

static void on(const char *command, dispatch_block_t run) {
  int token;
  char *name;
  asprintf(&name, "aghub-ms2.%d.%s", getpid(), command);
  notify_register_dispatch(name, &token, dispatch_get_main_queue(), ^(int t) {
    run();
    fprintf(stderr, "ms2: %s\n", command);
  });
  free(name);
}

__attribute__((constructor)) static void start(void) {
  // The app's children have no NSApp to play to.
  unsetenv("DYLD_INSERT_LIBRARIES");
  answer(NSWorkspace.class, @selector(accessibilityDisplayShouldReduceMotion), ^BOOL(id self) { return reduceMotion; });
  answer(NSWorkspace.class, @selector(accessibilityDisplayShouldIncreaseContrast), ^BOOL(id self) { return moreContrast; });
  CGFloat (*real)(id, SEL) = (CGFloat(*)(id, SEL))method_getImplementation(
      class_getInstanceMethod(NSWindow.class, @selector(backingScaleFactor)));
  answer(NSWindow.class, @selector(backingScaleFactor), ^CGFloat(id self) {
    return backing ?: real(self, @selector(backingScaleFactor));
  });
  setAppearance = (void (*)(id, SEL, NSAppearance *))method_getImplementation(
      class_getInstanceMethod(NSApplication.class, @selector(setAppearance:)));
  answer(NSApplication.class, @selector(setAppearance:), ^(id self, NSAppearance *a) {
    asked = a;
    setAppearance(self, @selector(setAppearance:), a ?: desktop);
  });
  void (^accessibility)(void) = ^{ workspacePost(NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification); };
  on("dark", ^{ turn(NSAppearanceNameDarkAqua); });
  on("light", ^{ turn(NSAppearanceNameAqua); });
  on("motion-less", ^{ reduceMotion = YES; accessibility(); });
  on("motion-full", ^{ reduceMotion = NO; accessibility(); });
  on("contrast-more", ^{ moreContrast = YES; accessibility(); });
  on("contrast-normal", ^{ moreContrast = NO; accessibility(); });
  on("display-1x", ^{ display(1); });
  on("display-own", ^{ display(0); });
  on("sleep", ^{ workspacePost(NSWorkspaceWillSleepNotification); });
  on("wake", ^{ workspacePost(NSWorkspaceDidWakeNotification); });
  fprintf(stderr, "ms2: ready\n");
}
