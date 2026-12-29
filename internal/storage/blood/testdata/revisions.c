// Storage revision and receipt invariants across the public ABI, without cgo.
#include "bridge.h"
#include <assert.h>
#include <inttypes.h>
#include <stdio.h>
#include <string.h>
#ifdef NDEBUG
#error "Revision checks require assertions"
#endif

static char reply[32768];

static const char *call(uint64_t h, const char *request) {
    // Exercise retained replies even for large metadata. Never redispatch a PUT.
    int64_t n = stow_blood_call(h, (const uint8_t *)request, strlen(request),
                               (uint8_t *)reply, 1);
    assert(n > 1 && (size_t)n < sizeof reply);
    assert(stow_blood_take_result(h, (uint8_t *)reply, n) == n);
    reply[n] = 0;
    return reply;
}

static const char *success(uint64_t h, const char *request) {
    const char *result = call(h, request);
    if (strncmp(result, "{\"ok\":true,", 11)) {
        fprintf(stderr, "unexpected reply: %.256s\n", result);
        assert(0);
    }
    return result;
}

static uint64_t revision(uint64_t h) {
    const char *result = success(h, "{\"op\":\"usage_revision\"}");
    uint64_t value;
    int end = 0;
    assert(sscanf(result, "{\"ok\":true,\"data\":{\"revision\":%" SCNu64 "}}%n", &value, &end) == 1);
    assert(end > 0 && !result[end]);
    return value;
}

static void usage(uint64_t h, unsigned bytes, unsigned objects) {
    const char *result = success(h, "{\"op\":\"scan_object_usage\",\"bucket\":\"reply\"}");
    char expected[128];
    snprintf(expected, sizeof expected, "{\"ok\":true,\"data\":{\"bytes\":%u,\"objects\":%u}}", bytes, objects);
    assert(!strcmp(result, expected));
}

static uint64_t open_store(const char *kind, const char *path) {
    stow_result r = stow_go_open((const uint8_t *)kind, strlen(kind),
                                (const uint8_t *)path, strlen(path));
    assert(r.handle && !r.detail[0]);
    return r.handle;
}

static void revisions(const char *kind, const char *path) {
    uint64_t h = open_store(kind, path);
    success(h, "{\"op\":\"create_bucket\",\"bucket\":\"reply\"}");
    const unsigned sizes[] = {8, 4096, 8192};
    unsigned count = 0;
    for (unsigned i = 0; i < 3; ++i) {
        char label[8193], request[8704];
        memset(label, 'x', sizes[i]);
        label[sizes[i]] = 0;
        for (int conditional = 0; conditional <= 1; ++conditional) {
            int n = snprintf(request, sizeof request,
                "{\"op\":\"put_object\",\"bucket\":\"reply\",\"key\":\"%u-%d\","
                "\"if_none_match\":\"%s\",\"body\":\"aW5pdGlhbA==\",\"metadata\":[[\"label\",\"%s\"]]}",
                sizes[i], conditional, conditional ? "*" : "", label);
            assert(n > 0 && (size_t)n < sizeof request);
            uint64_t before = revision(h);
            assert(strstr(success(h, request), label));
            assert(revision(h) == before + 1);
            if (conditional) {
                assert(strstr(call(h, request), "\"error\":\"PreconditionFailed\""));
                assert(revision(h) == before + 1);
            }
            ++count;
            usage(h, 7 * count, count);
        }
    }
    const char *put = "{\"op\":\"put_object\",\"bucket\":\"reply\",\"key\":\"guarded\","
        "\"guard_present\":true,\"guard_absent\":true,\"request_key\":\"once\",\"body\":\"b2s=\"}";
    const char *resolve = "{\"op\":\"resolve_save_request\",\"bucket\":\"reply\","
        "\"key\":\"guarded\",\"request_key\":\"once\"}";
    uint64_t before = revision(h);
    success(h, put);
    assert(revision(h) == before + 1);
    if (*path) {
        assert(stow_blood_close(h) == 0);
        h = open_store(kind, path);
    }
    usage(h, 44, 7);
    before = revision(h);
    assert(strstr(success(h, resolve), "\"outcome\":\"committed\""));
    success(h, put);
    assert(strstr(call(h, "{\"op\":\"put_object\",\"bucket\":\"reply\",\"key\":\"guarded\","
        "\"guard_present\":true,\"guard_absent\":true,\"body\":\"eA==\"}"), "\"error\":\"SaveConflict\""));
    assert(revision(h) == before);
    usage(h, 44, 7);
    assert(stow_blood_close(h) == 0);
}

int main(int argc, char **argv) {
    assert(argc == 2);
    blood_thread_enter();
    revisions("memory", "");
    revisions("filesystem", argv[1]);
    blood_thread_leave();
}
