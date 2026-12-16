// Private, inherited socket pair and an unlinked shared-memory object.
// The engine owns the BGRA buffer until it signals a frame. The view
// acknowledges the copy before the engine may overwrite it.
#import <Cocoa/Cocoa.h>
#include <sys/socket.h>
#include <sys/mman.h>
#include <fcntl.h>
#include <unistd.h>
#define FRAME_BYTES (128UL << 20)
static BOOL frameFits(int w, int h) {
    return w > 0 && h > 0 && w <= 16384 && h <= 16384 && (size_t)w * h * 4 <= FRAME_BYTES;
}
static void receive(NSFileHandle *socket, void (^consume)(NSArray *)) {
    NSMutableData *buffer = [NSMutableData data];
    socket.readabilityHandler = ^(NSFileHandle *file) {
      NSData *chunk = file.availableData;
      if (!chunk.length) {
          file.readabilityHandler = nil;
          dispatch_async(dispatch_get_main_queue(), ^{
            consume(nil);
          });
          return;
      }
      [buffer appendData:chunk];
      for (;;) {
          const char *bytes = buffer.bytes;
          const char *end = memchr(bytes, '\n', buffer.length);
          if (!end)
              break;
          NSUInteger count = end - bytes;
          NSData *line = [buffer subdataWithRange:NSMakeRange(0, count)];
          [buffer replaceBytesInRange:NSMakeRange(0, count + 1) withBytes:NULL length:0];
          NSArray *message = [NSJSONSerialization JSONObjectWithData:line options:0 error:nil];
          if ([message isKindOfClass:NSArray.class] && message.count)
              dispatch_async(dispatch_get_main_queue(), ^{
                consume(message);
              });
      }
    };
}
static void transmit(NSFileHandle *file, NSArray *message) {
    if (!file)
        return;
    NSMutableData *data = [[NSJSONSerialization dataWithJSONObject:message options:0 error:nil] mutableCopy];
    [data appendBytes:"\n" length:1];
    [file writeData:data error:nil];
}
static NSFileHandle *channel(int fd) {
    int yes = 1;
    setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &yes, sizeof(yes));
    return [[NSFileHandle alloc] initWithFileDescriptor:fd closeOnDealloc:YES];
}
