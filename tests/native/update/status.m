#import <Foundation/Foundation.h>

// Sparkle publishes installation info only after the launcher receives
// SPUInstallationFinishedStage1 and returns the appcast item to Autoupdate.
@protocol SUStatusInfoProtocol
- (void)probeStatusInfoWithReply:(void (^)(NSData *info))reply;
@end

int main(int argc, char **argv) {
    @autoreleasepool {
        if (argc != 2) return 2;
        NSString *name = [NSString stringWithFormat:@"%s-spks", argv[1]];
        NSXPCConnection *connection = [[NSXPCConnection alloc] initWithMachServiceName:name options:0];
        connection.remoteObjectInterface = [NSXPCInterface interfaceWithProtocol:@protocol(SUStatusInfoProtocol)];
        [connection resume];
        id<SUStatusInfoProtocol> proxy = [connection remoteObjectProxyWithErrorHandler:^(NSError *error) {
            exit(1);
        }];
        [proxy probeStatusInfoWithReply:^(NSData *info) {
            exit(info.length ? 0 : 1);
        }];
        dispatch_main();
    }
}
