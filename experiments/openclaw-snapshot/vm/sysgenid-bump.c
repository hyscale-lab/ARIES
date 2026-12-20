// Raises the guest's system generation counter (/dev/sysgenid), which tells
// snapshot-safe OpenSSL to reseed. Prints the new counter. Needs root.
//
// The ioctl is SYSGENID_TRIGGER_GEN_UPDATE from the driver's patch series
// (https://lkml.org/lkml/2021/3/8/677); its argument is the lowest acceptable
// new value.
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <unistd.h>

int main(void) {
  int fd = open("/dev/sysgenid", O_RDWR);
  if (fd < 0) { perror("open /dev/sysgenid"); return 1; }
  volatile uint32_t *gen = mmap(NULL, sysconf(_SC_PAGESIZE), PROT_READ, MAP_SHARED, fd, 0);
  if (gen == MAP_FAILED) { perror("mmap"); return 1; }
  uint32_t before = *gen;
  if (ioctl(fd, _IO(0xE4, 3), before + 1) < 0) { perror("ioctl"); return 1; }
  printf("{\"before\": %u, \"after\": %u}\n", before, *gen);
  return *gen == before;
}
