#ifndef STOW_GO_BRIDGE_H
#define STOW_GO_BRIDGE_H
#include <stdio.h>
#include "stow_blood.h"

// An open-only translation unit may otherwise have no strong reference
// that extracts the archive member rooting the optional ABI 1 exports.
__attribute__((used)) static __typeof__(&stow_blood_call) const stow_dispatch_root = stow_blood_call;

// These symbols are optional in ABI 1. The generated header may predate them.
#ifdef __APPLE__
// Darwin's static linker rejects unresolved weak imports. The archive
// roots the optional functions alongside the mandatory dispatch path.
#include <dlfcn.h>
typedef uint64_t (*open_fn)(const uint8_t *, size_t, const uint8_t *, size_t, uint8_t *, size_t);
typedef int64_t (*take_fn)(uint64_t, uint8_t *, size_t);
typedef int32_t (*discard_fn)(uint64_t);
#define stow_blood_discard_trapped ((discard_fn)dlsym(RTLD_SELF, "stow_blood_discard_trapped"))
typedef int64_t (*capacity_fn)(uint64_t, const uint8_t *, size_t);
#define stow_blood_open_retaining ((open_fn)dlsym(RTLD_SELF, "stow_blood_open_retaining"))
#define stow_blood_take_result ((take_fn)dlsym(RTLD_SELF, "stow_blood_take_result"))
#define stow_blood_reply_capacity ((capacity_fn)dlsym(RTLD_SELF, "stow_blood_reply_capacity"))
#else
extern int32_t stow_blood_discard_trapped(uint64_t) __attribute__((weak));
extern uint64_t stow_blood_open_retaining(const uint8_t *, size_t, const uint8_t *, size_t, uint8_t *, size_t) __attribute__((weak));
extern int64_t stow_blood_take_result(uint64_t, uint8_t *, size_t) __attribute__((weak));
extern int64_t stow_blood_reply_capacity(uint64_t, const uint8_t *, size_t) __attribute__((weak));
#endif

typedef struct {
    uint64_t handle;
    int64_t status;
    char detail[512];
} stow_result;

// Blood's diagnostic belongs to the calling thread and expires at the next
// export. Copy it before returning to the Go scheduler, including on close.
static void stow_capture(stow_result *r, uint64_t handle) {
    int code = blood_cdylib_last_trap();
    if (code) {
        snprintf(r->detail, sizeof r->detail, "trap %d: %s", code, blood_last_trap_msg());
        r->status = -1;
        r->handle = 0;
        if (stow_blood_discard_trapped) {
            int retired = stow_blood_discard_trapped(handle);
            // Cleanup itself is another export. Its trap returns zero too;
            // preserve the original diagnostic and fail closed on that path.
            if (blood_cdylib_last_trap() || retired < 0)
                r->status = -9;
            else if (retired > 0)
                r->status = -8;
        }
    }
}

static stow_result stow_go_open(const uint8_t *kind, size_t kn, const uint8_t *dir, size_t dn) {
    stow_result r = {0};
    blood_thread_enter();
    if (stow_blood_abi_version() != 1 || !stow_blood_open_retaining || !stow_blood_take_result) {
        snprintf(r.detail, sizeof r.detail, "ABI 1 retained replies unavailable; rebuild libstow_blood.a");
    } else {
        r.handle = stow_blood_open_retaining(kind, kn, dir, dn, (uint8_t *)r.detail, sizeof r.detail);
    }
    stow_capture(&r, 0);
    return r;
}

// Keep the Go store lock through dispatch and take, even after cancellation.
enum stow_op { STOW_JSON, STOW_BODY, STOW_GET, STOW_RANGE, STOW_TAKE, STOW_CLOSE, STOW_PLAN };

static stow_result stow_go_invoke(enum stow_op op, uint64_t h, const uint8_t *req, size_t n,
                                  const uint8_t *body, size_t bn, uint8_t *out, size_t cap) {
    stow_result r = {0};
    blood_thread_enter();
    switch (op) {
    case STOW_JSON: r.status = stow_blood_call(h, req, n, out, cap); break;
    case STOW_BODY: r.status = stow_blood_call_body(h, req, n, body, bn, out, cap); break;
    case STOW_GET: r.status = stow_blood_get_object(h, req, n, out, cap); break;
    case STOW_RANGE: r.status = stow_blood_get_object_range(h, req, n, out, cap); break;
    case STOW_TAKE: r.status = stow_blood_take_result(h, out, cap); break;
    case STOW_CLOSE: r.status = stow_blood_close(h); break;
    case STOW_PLAN:
        // Earlier retaining libraries have no preflight. Keep the original
        // take-only control path; never assume an unknown command is a read.
        if (!stow_blood_reply_capacity) {
            r.status = 4096;
            return r;
        }
        r.status = stow_blood_reply_capacity(h, req, n);
        break;
    }
    stow_capture(&r, h);
    // The original retaining prototype overloaded -4 for both conditions.
    if (r.status == -4 && !stow_blood_reply_capacity)
        r.status = -7;
    return r;
}
#endif
