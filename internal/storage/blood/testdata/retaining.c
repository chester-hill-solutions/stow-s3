// Link against the same static archive and generated header as the Go caller.
#include "bridge.h"
#ifdef NDEBUG
#error "The retention fixture requires active assertions"
#endif
#include <assert.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>

static const uint8_t memory[] = "memory";
static const uint8_t create[] = "{\"op\":\"create_bucket\",\"bucket\":\"reply\"}";
static const uint8_t revision[] = "{\"op\":\"usage_revision\"}";
static const uint8_t success[] = "{\"ok\":true,\"data\":{}}";
#define ARG(x) x, sizeof(x)-1

static uint64_t open_memory(void) {
    stow_result r = stow_go_open(ARG(memory), NULL, 0);
    assert(r.handle && !r.detail[0]);
    return r.handle;
}

static void lifecycle(void) {
    uint8_t out[510];
    uint64_t old = stow_blood_open(ARG(memory), NULL, 0);
    assert(old && stow_blood_call(old, ARG(create), NULL, 0) > 0);
    assert(stow_blood_take_result(old, out, sizeof out) < 0);
    assert(stow_blood_close(old) == 0);

    uint64_t a = open_memory(), b = open_memory();
    memset(out, 0xa5, sizeof out);
    int64_t n = stow_blood_call(a, ARG(create), out, 1);
    assert(n == sizeof(success)-1);
    if (stow_blood_reply_capacity) {
        const uint8_t list[] = "{\"op\":\"list_objects_v2\"}";
        const uint8_t unknown[] = "{\"op\":\"future_command\"}";
        assert(stow_blood_reply_capacity(a, ARG(list)) == 0);
        assert(stow_blood_reply_capacity(a, ARG(create)) >= n);
        assert(stow_blood_reply_capacity(a, ARG(unknown)) > 0);
        stow_result bad = stow_go_invoke(STOW_PLAN, a, NULL, 1, NULL, 0, NULL, 0);
        assert(bad.status == -1 && strstr(bad.detail, "trap "));
    }
    assert(stow_blood_call(b, ARG(revision), NULL, 0) > n);
    assert(stow_blood_take_result(a, out, n-1) == n);
    for (size_t i = 0; i < sizeof out; i++) assert(out[i] == 0xa5);
    // A refused destination leaves the first dispatch available for a retry.
    stow_result trap = stow_go_invoke(STOW_TAKE, a, NULL, 0, NULL, 0, NULL, n);
    assert(trap.status == -1 && strstr(trap.detail, "trap "));
    assert(stow_blood_take_result(a, out, n) == n && !memcmp(out, success, n));
    assert(stow_blood_take_result(a, out, n) < 0);
    assert(stow_blood_call(b, ARG(create), NULL, 0) == n);
    assert(stow_blood_take_result(b, out, n) == n && !memcmp(out, success, n));
    assert(stow_blood_close(a) == 0 && stow_blood_close(b) == 0);
}

static void *refused_on_another_thread(void *arg) {
    uint64_t h = *(const uint64_t *)arg;
    blood_thread_enter();
    assert(stow_blood_call(h, ARG(create), NULL, 0) == -4);
    assert(!blood_cdylib_last_trap());
    assert(stow_blood_take_result(h, NULL, 0) == -3);
    blood_thread_leave();
    return NULL;
}

static void exhaustion(void) {
    uint64_t handles[64];
    size_t used = 0;
    for (; used < 64; used++) {
        handles[used] = open_memory();
        int64_t n = stow_blood_call(handles[used], ARG(create), NULL, 0);
        if (n == -4) break;
        assert(n == sizeof(success)-1);
    }
    assert(used == 16);
    // Superseding a held result must still leave exactly 16 reservations.
    assert(stow_blood_call(handles[1], ARG(revision), NULL, 0) > sizeof(success)-1);
    pthread_t thread;
    assert(!pthread_create(&thread, NULL, refused_on_another_thread, &handles[used]));
    assert(!pthread_join(thread, NULL));
    assert(stow_blood_close(handles[0]) == 0);
    assert(stow_blood_close(handles[0]) < 0);
    uint8_t out[510];
    assert(stow_blood_call(handles[used], ARG(create), out, sizeof out) == sizeof(success)-1);
    assert(!memcmp(out, success, sizeof(success)-1));
    for (size_t i = 1; i <= used; i++) assert(stow_blood_close(handles[i]) == 0);
}

// Run unchanged with the normal limit and with MAX_REPLY reduced to 256 KiB.
// In the latter case the first PUT must be refused before the create-only
// condition is consumed, and the listing must advertise a direct read.
static void planned_delivery(void) {
    assert(stow_blood_reply_capacity);
    const uint8_t start[] = "{\"op\":\"put_object\",\"bucket\":\"reply\",\"key\":\"x\","
                            "\"if_none_match\":\"*\",\"body\":\"b2s=\",\"metadata\":[[\"label\",\"";
    const uint8_t end[] = "\"]]}";
    const uint8_t list[] = "{\"op\":\"list_objects_v2\",\"bucket\":\"reply\",\"max_keys\":1}";
    const size_t label = 512 * 1024;
    size_t len = sizeof(start)-1 + label + sizeof(end)-1;
    uint8_t *req = malloc(len);
    assert(req);
    memcpy(req, start, sizeof(start)-1);
    memset(req + sizeof(start)-1, 'z', label);
    memcpy(req + sizeof(start)-1 + label, end, sizeof(end)-1);
    uint64_t h = open_memory();
    int64_t bound = stow_blood_reply_capacity(h, req, len);
    assert(bound > (int64_t)label);
    uint8_t *out = malloc(bound);
    assert(out);
    assert(stow_blood_call(h, ARG(create), out, bound) == sizeof(success)-1);
    // A rejected create must not inflate future unrelated reservations.
    const uint8_t tiny[] = "{\"op\":\"put_object\",\"bucket\":\"reply\",\"key\":\"x\",\"body\":\"b2s=\"}";
    const uint8_t copy[] = "{\"op\":\"copy_object\",\"source_bucket\":\"reply\",\"source_key_b64\":\"eA==\",\"dest_bucket\":\"reply\",\"dest_key\":\"y\"}";
    const uint8_t other[] = "{\"op\":\"complete_multipart\",\"upload_id\":\"unrelated\"}";
    const uint8_t saved[] = "{\"op\":\"put_object\",\"request_key\":\"other\"}";
    assert(stow_blood_call(h, ARG(tiny), out, bound) > 0);
    int64_t small = stow_blood_reply_capacity(h, ARG(copy));
    int64_t completion = stow_blood_reply_capacity(h, ARG(other));
    int64_t receipt = stow_blood_reply_capacity(h, ARG(saved));
    int64_t refused = stow_blood_call(h, req, len, out, bound);
    assert(refused > 0 && refused < bound);
    out[refused] = 0;
    assert(strstr((char *)out, "PreconditionFailed"));
    assert(stow_blood_reply_capacity(h, ARG(copy)) == small);
    assert(stow_blood_reply_capacity(h, ARG(other)) == completion);
    assert(stow_blood_reply_capacity(h, ARG(saved)) == receipt);
    const uint8_t remove[] = "{\"op\":\"delete_object\",\"bucket\":\"reply\",\"key\":\"x\"}";
    assert(stow_blood_call(h, ARG(remove), out, bound) > 0);
    // The new dispatch abandons the previous reply even on size refusal.
    assert(stow_blood_call(h, ARG(revision), NULL, 0) > 0);
    int64_t n = stow_blood_call(h, req, len, NULL, 0);
#ifdef STOW_TRAP_FIXTURE
    assert(n == -6);
    assert(stow_blood_take_result(h, out, bound) == -3);
    n = stow_blood_call(h, req, len, out, bound);
#else
    assert(n > (int64_t)label && n <= bound);
    assert(stow_blood_take_result(h, out, n) == n);
#endif
    assert(n > (int64_t)label && n <= bound && !memcmp(out, "{\"ok\":true", 10));
    assert(stow_blood_reply_capacity(h, ARG(copy)) > (int64_t)label);
    const uint8_t replace[] = "{\"op\":\"copy_object\",\"source_bucket\":\"reply\",\"source_key\":\"x\","
                              "\"dest_bucket\":\"reply\",\"dest_key\":\"z\",\"replace_metadata\":true}";
    int64_t replaced = stow_blood_reply_capacity(h, ARG(replace));
    assert(replaced > 0 && replaced < 4096);
    int64_t copied = stow_blood_call(h, ARG(replace), out, replaced);
    assert(copied > 0 && copied < replaced && !memcmp(out, "{\"ok\":true", 10));
    assert(stow_blood_reply_capacity(h, ARG(other)) == completion);
    assert(stow_blood_reply_capacity(h, ARG(saved)) == receipt);
    int64_t page = stow_blood_call(h, ARG(list), NULL, 0);
#ifdef STOW_TRAP_FIXTURE
    assert(page < -(int64_t)label && page >= -bound);
    assert(stow_blood_take_result(h, out, bound) == -3);
    page = -page;
    assert(stow_blood_call(h, ARG(list), out, page) == page);
#else
    assert(page > (int64_t)label && page <= bound);
    assert(stow_blood_take_result(h, out, page) == page);
#endif
    assert(!memcmp(out, "{\"ok\":true", 10));
    assert(stow_blood_close(h) == 0);
    free(out);
    free(req);
}

#ifdef STOW_TRAP_FIXTURE
// Keep the body length at six digits so only the payload length changes.
// A reply one byte over the private ceiling must never occupy a slot.
static void exact_limit(void) {
    enum { limit = 256 * 1024 };
    const uint8_t put[] = "{\"op\":\"put_object\",\"bucket\":\"reply\",\"key\":\"x\",\"body_raw\":true}";
    const uint8_t get[] = "{\"bucket\":\"reply\",\"key\":\"x\"}";
    const uint8_t range[] = "{\"bucket\":\"reply\",\"key\":\"x\",\"offset\":1,\"length\":4}";
    uint8_t *body = malloc(limit), *out = malloc(limit);
    assert(body && out);
    for (size_t i = 0; i < limit; i++) body[i] = (uint8_t)i;
    uint64_t held[16];
    size_t bytes = 0;
    for (size_t i = 0; i < 16; i++) {
        uint64_t h = held[i] = open_memory();
        assert(stow_blood_call(h, ARG(create), out, limit) == sizeof(success)-1);
        assert(stow_blood_call_body(h, ARG(put), body, limit, out, 1) > 1);
        // GET supersedes the body reply. Size ranges against this same
        // object's header so variable timestamp precision cannot skew them.
        int64_t oversized = stow_blood_get_object(h, ARG(get), NULL, 0);
        assert(oversized < -limit && oversized > -limit-4096);
        size_t payload = 2 * limit + oversized;
        if (!i) bytes = payload;
        char request[128];
        for (int extra = 1; extra >= 0; --extra) {
            int len = snprintf(request, sizeof request,
                "{\"bucket\":\"reply\",\"key\":\"x\",\"offset\":0,\"length\":%zu}", payload + extra);
            assert(len > 0 && len < sizeof request);
            int64_t got = stow_blood_get_object_range(h, (const uint8_t *)request, len, NULL, 0);
            if (extra) {
                assert(got == -limit-1);
                assert(stow_blood_take_result(h, out, limit) == -3);
            } else {
                assert(got == limit);
            }
        }
        memset(out, 0xa5, limit);
        assert(stow_blood_take_result(h, out, limit-1) == limit);
        for (size_t j = 0; j < limit; j++) assert(out[j] == 0xa5);
    }
    uint64_t extra = open_memory();
    assert(stow_blood_call(extra, ARG(create), out, limit) == -4);
    assert(stow_blood_take_result(held[0], out, limit) == limit);
    assert(!memcmp(out + limit - bytes, body, bytes));
    assert(stow_blood_call(extra, ARG(create), out, limit) == sizeof(success)-1);
    assert(!memcmp(out, success, sizeof(success)-1));
    assert(stow_blood_close(extra) == 0);
    int64_t n = stow_blood_get_object_range(held[0], ARG(range), NULL, 0);
    assert(n > 4 && n < limit);
    assert(stow_blood_take_result(held[0], out, n-1) == n);
    assert(stow_blood_take_result(held[0], out, n) == n);
    assert(!memcmp(out + n-4, body+1, 4));
    for (size_t i = 0; i < 16; i++) assert(stow_blood_close(held[i]) == 0);
    free(body);
    free(out);
}

// The private archive starts and joins a closing pthread while TAKE holds
// the borrow. The close must fail immediately, leaving the reply intact.
static void concurrent_close(void) {
    uint8_t out[515];
    uint64_t h = open_memory();
    int64_t n = stow_blood_call(h, ARG(create), NULL, 0);
    assert(n == sizeof(success)-1);
    assert(stow_blood_take_result(h, out, 514) == n);
    assert(!memcmp(out, success, n));
    assert(stow_blood_take_result(h, out, sizeof out) == -3);
    // A second overlap inside dispatch, with a reservation already held.
    assert(stow_blood_call(h, ARG(revision), out, 515) > 0);
    assert(stow_blood_close(h) == 0);
    assert(stow_blood_take_result(h, out, sizeof out) == -2);
    exhaustion();
}

static void trapped_take(void) {
    uint8_t out[516];
    uint64_t h = open_memory();
    assert(stow_blood_call(h, ARG(create), NULL, 0) == sizeof(success)-1);
    stow_result r = stow_go_invoke(STOW_TAKE, h, NULL, 0, NULL, 0, out, sizeof out);
    assert(r.status == -8 && strstr(r.detail, "arena_out_of_memory"));
    assert(stow_blood_close(h) == -1);
    exhaustion();
}

// The private fixture asks for an impossible allocation before and after publication.
static void trapped_borrow(const char *dir) {
    const uint8_t disk[] = "filesystem";
    const uint8_t head[] = "{\"op\":\"head_bucket\",\"bucket\":\"reply\"}";
    uint8_t out[513];
    for (size_t cap = 512; cap <= 513; ++cap) {
        stow_result opened = stow_go_open(ARG(disk), (const uint8_t *)dir, strlen(dir));
        assert(opened.handle);
        stow_result trap = stow_go_invoke(STOW_JSON, opened.handle, ARG(create), NULL, 0, out, cap);
        assert(trap.status == -8 && strstr(trap.detail, "arena_out_of_memory"));
        assert(stow_blood_discard_trapped(opened.handle) == 0);
        assert(stow_blood_call(opened.handle, ARG(revision), out, sizeof out) == -2);
        assert(stow_blood_close(opened.handle) < 0);
        // The same directory must reopen and expose exactly the durable outcome.
        opened = stow_go_open(ARG(disk), (const uint8_t *)dir, strlen(dir));
        assert(opened.handle);
        int64_t n = stow_blood_call(opened.handle, ARG(head), out, 511);
        assert(n > 0 && n < 511);
        out[n] = 0;
        assert(strstr((char *)out, cap == 512 ? "BucketNotFound" : "\"ok\":true"));
        assert(stow_blood_close(opened.handle) == 0);
        exhaustion();
    }
}
#endif

int main(int argc, char **argv) {
#ifdef STOW_TRAP_FIXTURE
    assert(argc == 2);
#else
    (void)argc;
    (void)argv;
#endif
    blood_thread_enter();
    assert(stow_blood_abi_version() == 1);
    assert(stow_blood_discard_trapped);
    lifecycle();
    exhaustion();
    planned_delivery();
    exhaustion();
#ifdef STOW_TRAP_FIXTURE
    exact_limit();
    concurrent_close();
    trapped_take();
    trapped_borrow(argv[1]);
#endif
    blood_thread_leave();
    puts("retaining OK");
}
