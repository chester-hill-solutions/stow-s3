// Build as a legacy consumer of the current archive, or as a current
// consumer of a minimal archive that cannot serve retained replies.
#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifdef CURRENT_CALLER
#include "bridge.h"
#else
#include "stow_blood.h"
#endif

#ifdef LEGACY_LIBRARY
// GCC emits the unused bridge dispatch at -O0. Resolve its mandatory ABI 1
// references, but fail if refusal or trap cleanup ever dispatches a request.
int64_t stow_blood_call(uint64_t h, const uint8_t *req, size_t n, uint8_t *out, size_t cap) {
    abort();
}
int64_t stow_blood_call_body(uint64_t h, const uint8_t *req, size_t n,
                             const uint8_t *body, size_t len, uint8_t *out, size_t cap) {
    abort();
}
int64_t stow_blood_get_object(uint64_t h, const uint8_t *req, size_t n, uint8_t *out, size_t cap) {
    abort();
}
int64_t stow_blood_get_object_range(uint64_t h, const uint8_t *req, size_t n, uint8_t *out, size_t cap) {
    abort();
}
int32_t stow_blood_close(uint64_t h) { abort(); }
uint32_t stow_blood_abi_version(void) { return 1; }
int32_t blood_thread_enter(void) { return 0; }
#ifdef CLEANUP_TRAP
static int code = 1;
int32_t blood_cdylib_last_trap(void) { return code; }
const char *blood_last_trap_msg(void) { return code == 1 ? "original" : "cleanup"; }
int32_t stow_blood_discard_trapped(uint64_t h) {
    assert(h == 42);
    code = 2;
    return 0; // Sentinel returned by a trapped cleanup export.
}
#else
int32_t blood_cdylib_last_trap(void) { return 0; }
const char *blood_last_trap_msg(void) { return ""; }
#endif

// Any fallback to an old open would risk modifying a filesystem on refusal.
uint64_t stow_blood_open(const uint8_t *k, size_t kn, const uint8_t *d, size_t dn) {
    abort();
}
uint64_t stow_blood_open_with_error(const uint8_t *k, size_t kn, const uint8_t *d,
                                   size_t dn, uint8_t *out, size_t cap) {
    abort();
}
#else
#ifndef CURRENT_CALLER
// Exercise the original 4096-byte retry loop through frozen declarations.
// A create-only PUT detects a replay even if the revision stays unchanged.
static void legacy_put(uint64_t h, int raw) {
    const uint8_t create[] = "{\"op\":\"create_bucket\",\"bucket\":\"reply\"}";
    const uint8_t revision[] = "{\"op\":\"usage_revision\"}";
    const uint8_t body[] = {0, 255};
    uint8_t out[4096] = {0};
    int64_t n = stow_blood_call(h, create, sizeof create-1, out, sizeof out);
    assert(n > 0 && n < sizeof out && strstr((char *)out, "\"ok\":true"));
    char req[9000];
    char label[8193];
    memset(label, 'a', sizeof label-1);
    label[sizeof label-1] = 0;
    int len = snprintf(req, sizeof req, "{\"op\":\"put_object\",\"bucket\":\"reply\",\"key\":\"x\","
                       "\"if_none_match\":\"*\",\"metadata\":[[\"label\",\"%s\"]],%s}", label,
                       raw ? "\"body_raw\":true" : "\"body\":\"AP8=\"");
    assert(len > 0 && len < sizeof req);
    uint8_t *buf = out;
    size_t cap = sizeof out;
    for (int attempt = 0; attempt < 2; ++attempt) {
        memset(buf, 0xa5, cap);
        const uint8_t *p = (const uint8_t *)req;
        n = raw ? stow_blood_call_body(h, p, len, body, sizeof body, buf, cap)
                : stow_blood_call(h, p, len, buf, cap);
        if (attempt == 0) {
            assert(n > (int64_t)cap && n < 100000);
            for (size_t i = 0; i < cap; ++i) assert(buf[i] == 0xa5);
            cap = n;
            buf = malloc(cap + 1);
            assert(buf);
        }
    }
    assert(n > 8192 && n <= (int64_t)cap);
    buf[n] = 0;
    assert(strstr((char *)buf, "\"ok\":true") && strstr((char *)buf, label));
    free(buf);
    n = stow_blood_call(h, revision, sizeof revision-1, out, sizeof out);
    assert(n > 0 && n < sizeof out);
    out[n] = 0;
    assert(strstr((char *)out, "\"revision\":2}"));
}
#endif
int main(void) {
#ifdef CLEANUP_TRAP
    stow_result r = {0};
    stow_capture(&r, 42);
    assert(r.status == -9 && strstr(r.detail, "original"));
#elif defined(OPEN_ONLY)
    const uint8_t kind[] = "memory";
    stow_result r = stow_go_open(kind, sizeof kind - 1, NULL, 0);
    assert(r.handle && !r.detail[0]);
    assert(stow_blood_close(r.handle) == 0);
    blood_thread_leave();
#elif defined(CURRENT_CALLER)
    const uint8_t kind[] = "filesystem";
    stow_result r = stow_go_open(kind, sizeof kind - 1, (const uint8_t *)"unused", 6);
    assert(!r.handle && strstr(r.detail, "retained replies unavailable"));
#else
    const uint8_t kind[] = "memory";
    const uint8_t req[] = "{\"op\":\"list_buckets\"}";
    uint8_t out[128] = {0};
    blood_thread_enter();
    assert(stow_blood_abi_version() == 1);
    uint64_t h = stow_blood_open_with_error(kind, sizeof kind - 1, NULL, 0, out, sizeof out);
    assert(h);
    int64_t n = stow_blood_call(h, req, sizeof req - 1, NULL, 0);
    assert(n > 0 && n < sizeof out);
    assert(stow_blood_call(h, req, sizeof req - 1, out, n) == n);
    assert(strstr((char *)out, "\"buckets\":[]"));
    legacy_put(h, 1);
    assert(stow_blood_close(h) == 0);
    h = stow_blood_open(kind, sizeof kind - 1, NULL, 0);
    assert(h);
    legacy_put(h, 0);
    assert(stow_blood_close(h) == 0);
    blood_thread_leave();
#endif
    puts("compatibility OK");
}
#endif
