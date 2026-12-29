#include <stdatomic.h>
#include <stdint.h>

// One slot covers an entire reply, even when its size is unknown before
// publication. No state from one store is visible to another.
static _Atomic uint32_t outstanding;

// An @export trap unwinds the Blood stack without running ordinary cleanup.
// Remember only non-heap resources for the current foreign-thread call.
// The caller must copy its trap diagnostic and discard on this same thread
// before entering another operation. A normal return disarms the record.
static _Thread_local struct {
    uint64_t handle;
    int32_t fd;
    uint32_t reserved;
    uint32_t active;
} guard;

void stow_blood_arm(uint64_t handle, int32_t fd, uint32_t reserved) {
    guard.handle = handle;
    guard.fd = fd;
    guard.reserved = reserved;
    guard.active = 1;
}

void stow_blood_disarm(void) {
    guard.active = 0;
}

uint32_t stow_blood_armed(uint64_t handle) {
    return guard.active && guard.handle == handle;
}

int32_t stow_blood_abandon(void) {
    guard.active = 0;
    if (guard.reserved)
        atomic_fetch_sub(&outstanding, 1);
    return guard.fd;
}

uint32_t stow_blood_reserve_slot(void) {
    uint32_t n = atomic_load(&outstanding);
    while (n < 16) {
        if (atomic_compare_exchange_weak(&outstanding, &n, n + 1)) {
            guard.reserved = 1;
            return 1;
        }
    }
    return 0;
}

void stow_blood_release_slot(void) {
    guard.reserved = 0;
    atomic_fetch_sub(&outstanding, 1);
}

// Weak imports alone do not extract archive members on ELF. The mandatory
// dispatch path links this object, which roots the opt-in exports.
#include <stddef.h>
extern uint64_t stow_blood_open_retaining(const uint8_t *, size_t, const uint8_t *, size_t, uint8_t *, size_t);
extern int64_t stow_blood_take_result(uint64_t, uint8_t *, size_t);
extern int64_t stow_blood_reply_capacity(uint64_t, const uint8_t *, size_t);
__attribute__((used)) static __typeof__(&stow_blood_open_retaining) const retain_open = stow_blood_open_retaining;
__attribute__((used)) static __typeof__(&stow_blood_take_result) const retain_take = stow_blood_take_result;
__attribute__((used)) static __typeof__(&stow_blood_reply_capacity) const retain_capacity = stow_blood_reply_capacity;

extern int32_t stow_blood_discard_trapped(uint64_t);
__attribute__((used)) static __typeof__(&stow_blood_discard_trapped) const retain_discard = stow_blood_discard_trapped;
