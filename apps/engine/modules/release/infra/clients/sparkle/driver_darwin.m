//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#include <sys/stat.h>
#import <Sparkle/SPUUpdater.h>
#import <Sparkle/SPUUpdaterDelegate.h>
#import <Sparkle/SUAppcastItem.h>
#import <Sparkle/SUErrors.h>
#import <Sparkle/SUUpdatePermissionResponse.h>
#import "_cgo_export.h"

static NSBundle *host;
static NSBundle *framework;
static NSString *packagedFeed;

static NSString *stringValue(id value) {
    if (![value isKindOfClass:NSString.class]) return @"";
    NSString *text = value;
    if (!text.UTF8String || strlen(text.UTF8String) != [text lengthOfBytesUsingEncoding:NSUTF8StringEncoding])
        return @"";
    return text;
}

static BOOL matchesPolicy(NSDictionary *info) {
    for (NSString *key in @[@"SUVerifyUpdateBeforeExtraction", @"SURequireSignedFeed",
                            @"SURequireFeedBundleIdentifier", @"SURequireInstallApproval",
                            @"SURequireAtomicInstall"]) {
        if (info[key] != (__bridge id)kCFBooleanTrue) return NO;
    }
    for (NSString *key in @[@"SUEnableAutomaticChecks", @"SUAutomaticallyUpdate",
                            @"SUAllowsAutomaticUpdates", @"SUAllowsKeyRotationBeforeExtraction",
                            @"SUEnableSystemProfiling"]) {
        if (info[key] != (__bridge id)kCFBooleanFalse) return NO;
    }
    id expiration = info[@"SUSignedFeedFailureExpirationInterval"];
    return [expiration isKindOfClass:NSNumber.class] &&
           CFGetTypeID((__bridge CFTypeRef)expiration) == CFNumberGetTypeID() &&
           [expiration isEqualToNumber:@0];
}

static BOOL hasPrograms(NSString *bundle) {
    NSString *version = [bundle stringByAppendingPathComponent:@"Versions/B"];
    for (NSString *name in @[@"Sparkle", @"Autoupdate", @"Updater.app/Contents/MacOS/Updater"]) {
        NSString *file = [version stringByAppendingPathComponent:name];
        struct stat info;
        if (lstat(file.fileSystemRepresentation, &info) != 0 || !S_ISREG(info.st_mode) ||
            !(info.st_mode & 0111) || ![NSFileManager.defaultManager isExecutableFileAtPath:file])
            return NO;
    }
    return YES;
}

Location inspectHost(const char *path) {
    @autoreleasepool {
        Location place = {0};
        packagedFeed = nil;
        NSString *app = [NSString stringWithUTF8String:path];
        NSString *bundle = [app stringByAppendingPathComponent:@"Contents/Frameworks/Sparkle.framework"];
        NSFileManager *files = NSFileManager.defaultManager;
        BOOL directory = NO;
        if (![files fileExistsAtPath:bundle isDirectory:&directory] || !directory) return place;
        host = [NSBundle bundleWithPath:app];
        NSDictionary *info = host.infoDictionary;
        if (!matchesPolicy(info)) return place;
        framework = [NSBundle bundleWithPath:bundle];
        place.framework = framework != nil && hasPrograms(bundle);
        packagedFeed = [stringValue(info[@"SUFeedURL"]) copy];
        place.feed = packagedFeed.length > 0;
        place.key = stringValue(info[@"SUPublicEDKey"]).length > 0;
        place.writable = [files isWritableFileAtPath:app] &&
                         [files isWritableFileAtPath:app.stringByDeletingLastPathComponent];
        place.translocated = [app.stringByResolvingSymlinksInPath.pathComponents containsObject:@"AppTranslocation"];
        place.version = strdup(stringValue(info[@"CFBundleShortVersionString"]).UTF8String);
        place.build = strdup(stringValue(info[@"CFBundleVersion"]).UTF8String);
        return place;
    }
}

// The updater and all its callbacks belong to the AppKit thread. A token is
// valid only while Go waits for the corresponding check or installation.
@interface FarolDriver : NSObject <NSApplicationDelegate, SPUUserDriver, SPUUpdaterDelegate>
@property(strong) SPUUpdater *updater;
@property(copy) void (^ready)(SPUUserUpdateChoice);
@property(copy) void (^cancel)(void);
@property uintptr_t token;
@property BOOL approved;
@property BOOL terminating;
@property BOOL accepted;
@property BOOL noUpdate;
@property(strong) NSError *failure;
@end

static FarolDriver *driver;

// Never forward a server-provided description, URL or arbitrary domain.
static NSString *knownDomain(NSError *error) {
    if ([@[@"SUSparkleErrorDomain", @"NSCocoaErrorDomain", @"NSURLErrorDomain",
           @"NSPOSIXErrorDomain", @"NSOSStatusErrorDomain"] containsObject:error.domain])
        return error.domain;
    return @"Sparkle";
}

@implementation FarolDriver
- (NSString *)feedURLStringForUpdater:(SPUUpdater *)updater {
    return packagedFeed;
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    if (self.approved) return NSTerminateNow;
    self.terminating = YES;
    kill(getpid(), SIGTERM);
    return NSTerminateLater;
}

- (void)finish:(BOOL)staged error:(NSError *)error {
    uintptr_t token = self.token;
    self.token = 0;
    if (!token) return;
    if (error) {
        NSMutableString *summary = [NSMutableString stringWithFormat:@"domain=%@ code=%ld", knownDomain(error), (long)error.code];
        // Sparkle wraps the reason, for example a wrong signature, in a general error.
        NSError *cause = error.userInfo[NSUnderlyingErrorKey];
        for (int depth = 0; depth < 4 && [cause isKindOfClass:NSError.class]; depth++) {
            [summary appendFormat:@" cause=%@:%ld", knownDomain(cause), (long)cause.code];
            cause = cause.userInfo[NSUnderlyingErrorKey];
        }
        updateFailure((char *)summary.UTF8String);
    }
    finishCycle(token, staged, error != nil);
}

- (void)check:(uintptr_t)token {
    if (self.updater.sessionInProgress) {
        self.token = token;
        [self finish:NO error:[NSError errorWithDomain:@"Sparkle" code:2 userInfo:nil]];
        return;
    }
    self.token = token;
    self.noUpdate = NO;
    self.accepted = NO;
    self.failure = nil;
    NSError *error = nil;
    if (!self.updater) {
        if ([framework loadAndReturnError:&error]) {
            Class updaterClass = NSClassFromString(@"SPUUpdater");
            self.updater = [[updaterClass alloc] initWithHostBundle:host applicationBundle:host
                                                         userDriver:self delegate:self];
        }
        if (![self.updater startUpdater:&error]) {
            self.updater = nil;
            [self finish:NO error:error ?: [NSError errorWithDomain:@"Sparkle" code:1 userInfo:nil]];
            return;
        }
    }
    // Saved preferences must never create a second scheduler or send a profile.
    if (self.updater.automaticallyChecksForUpdates) self.updater.automaticallyChecksForUpdates = NO;
    if (self.updater.sendsSystemProfile) self.updater.sendsSystemProfile = NO;
    [self.updater checkForUpdatesInBackground];
}

- (BOOL)updaterShouldPromptForPermissionToCheckForUpdates:(SPUUpdater *)updater {
    return NO;
}

- (void)showUpdatePermissionRequest:(SPUUpdatePermissionRequest *)request reply:(void (^)(SUUpdatePermissionResponse *))reply {
    reply([[NSClassFromString(@"SUUpdatePermissionResponse") alloc] initWithAutomaticUpdateChecks:NO sendSystemProfile:NO]);
}

- (void)showUpdateFoundWithAppcastItem:(SUAppcastItem *)item state:(SPUUserUpdateState *)state reply:(void (^)(SPUUserUpdateChoice))reply {
    // A resumed install can terminate the host immediately. Dismiss keeps
    // this release eligible for the next check and grants no approval.
    self.accepted = self.token && !self.approved && state.stage == SPUUserUpdateStageNotDownloaded &&
                    !item.informationOnlyUpdate &&
                    acceptRelease(self.token, (char *)stringValue(item.displayVersionString).UTF8String,
                                  (char *)stringValue(item.versionString).UTF8String);
    reply(self.accepted ? SPUUserUpdateChoiceInstall : SPUUserUpdateChoiceDismiss);
}

- (void)showReadyToInstallAndRelaunch:(void (^)(SPUUserUpdateChoice))reply {
    if (!self.token || !self.accepted || self.failure) {
        reply(SPUUserUpdateChoiceDismiss);
        return;
    }
    // Hold the only approval point until the desktop has actually exited.
    self.ready = reply;
    [self finish:YES error:nil];
}

- (BOOL)updaterShouldRelaunchApplication:(SPUUpdater *)updater {
    return NO;
}

- (void)showDownloadInitiatedWithCancellation:(void (^)(void))cancel {
    if (self.token && self.accepted) self.cancel = cancel;
    else cancel();
}

- (void)showDownloadDidStartExtractingUpdate {
    self.cancel = nil;
}

- (void)showUpdateNotFoundWithError:(NSError *)error acknowledgement:(void (^)(void))ack {
    self.noUpdate = YES;
    ack();
}

- (void)showUpdaterError:(NSError *)error acknowledgement:(void (^)(void))ack {
    self.failure = error;
    ack();
}

- (void)updater:(SPUUpdater *)updater didFinishUpdateCycleForUpdateCheck:(SPUUpdateCheck)check error:(NSError *)error {
    self.cancel = nil;
    self.ready = nil;
    [self finish:NO error:self.failure ?: (self.noUpdate || error.code == SUNoUpdateError ? nil : error)];
}

- (void)showUpdateInstalledAndRelaunched:(BOOL)relaunched acknowledgement:(void (^)(void))ack {
    ack();
}

- (void)showUserInitiatedUpdateCheckWithCancellation:(void (^)(void))cancel {}
- (void)showUpdateReleaseNotesWithDownloadData:(SPUDownloadData *)data {}
- (void)showUpdateReleaseNotesFailedToDownloadWithError:(NSError *)error {}
- (void)showDownloadDidReceiveExpectedContentLength:(uint64_t)length {}
- (void)showDownloadDidReceiveDataOfLength:(uint64_t)length {}
- (void)showExtractionReceivedProgress:(double)progress {}
// Sparkle now asks the app to end and replaces it after that. During a log-out
// AppKit already waits for the end and may not ask again.
- (void)showInstallingUpdateWithApplicationTerminated:(BOOL)ended retryTerminatingApplication:(void (^)(void))retry {
    if (self.approved && self.terminating) [self finish:NO error:nil];
}
- (void)dismissUpdateInstallation {}
- (void)showUpdateInFocus {}
@end

void runApplication(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
        driver = [FarolDriver new];
        NSApp.delegate = driver;
        [NSApp run];
    }
}

void stopApplication(int code) {
    dispatch_async(dispatch_get_main_queue(), ^{
        // A system request to quit holds the main thread in a loop of its own,
        // which stop does not leave. The desktop has ended: end with its code.
        if (driver.terminating) exit(code);
        [NSApp stop:nil];
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
            location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0
            context:nil subtype:0 data1:0 data2:0] atStart:NO];
    });
}

void startCheck(uintptr_t token) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [driver check:token];
    });
}

void endCheck(void) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        if (driver.token && driver.approved) {
            [driver finish:NO error:[NSError errorWithDomain:@"Sparkle" code:4 userInfo:nil]];
        }
        driver.token = 0;
        if (driver.cancel) driver.cancel();
        driver.cancel = nil;
    });
}

void approveUpdate(uintptr_t token) {
    dispatch_async(dispatch_get_main_queue(), ^{
        driver.token = token;
        if (!driver.ready || driver.failure) {
            [driver finish:NO error:[NSError errorWithDomain:@"Sparkle" code:3 userInfo:nil]];
            return;
        }
        void (^reply)(SPUUserUpdateChoice) = driver.ready;
        driver.ready = nil;
        driver.approved = YES;
        reply(SPUUserUpdateChoiceInstall);
    });
}

void discardUpdate(void) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        if (driver.ready) {
            void (^reply)(SPUUserUpdateChoice) = driver.ready;
            driver.ready = nil;
            reply(SPUUserUpdateChoiceDismiss);
        }
    });
}
