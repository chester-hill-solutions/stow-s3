import { test, expect } from "@playwright/test";
import { openHarness, invoke, reloadHarness, remoteStats, testKey } from "./helpers.mjs";

test("selected stages publish through the host transport and cached reads stay offline", async ({ page, context, request }) => {
  await openHarness(page); const key = testKey();
  for (const value of ["first", "second", "third"]) await invoke(page, "save", key, value);
  await invoke(page, "undo", key);
  expect((await invoke(page, "sync", key)).pending).toBe(false);
  const object = await request.get(`/api/object?key=${encodeURIComponent(key)}`);
  expect(await object.text()).toBe("second");
  await context.setOffline(true);
  expect((await invoke(page, "read", key)).text).toBe("second");
  expect((await invoke(page, "redo", key)).text).toBe("third");
  await context.setOffline(false);
  expect((await remoteStats(request, key)).writes).toBe(1);
});

// Unsafe browser behavior retained as evidence: the host owns routing and
// the content ETag cannot guard a competing metadata-only change.
for (const remap of [true, false]) {
  test(`unsafe file recovery: ${remap ? "host remaps key" : "metadata changes under same ETag"}`, async ({ page, request }) => {
    test.skip(Boolean(process.env.STOW_BROWSER_REMOTE_CONFIG) || process.env.STOW_BROWSER_ALLOW_LIVE === "1", "Local recovery characterization only");
    await openHarness(page);
    const key = testKey();
    const url = `/api/object?key=${encodeURIComponent(key)}`;
    const other = `/api/object?key=${encodeURIComponent("other/" + key)}`;
    await invoke(page, "save", key, "A");
    const { remoteETag } = await invoke(page, "sync", key);
    expect(remoteETag).toBeTruthy();
    const body = remap ? "B" : "A";
    await invoke(page, "save", key, body, { metadata: { revision: "B" } });
    const writes = [];
    let reopened = false;
    await page.route("**/api/object?*", async route => {
      const req = route.request();
      expect(new URL(req.url()).searchParams.get("key")).toBe(key);
      if (req.method() === "PUT") {
        writes.push([req.headers()["if-match"], req.headers()["x-stow-save-id"], req.postData()]);
        if (!reopened) {
          expect((await route.fetch()).status()).toBe(200);
          return route.abort("connectionreset");
        }
      }
      // Same SDK bucket/key. Only the host's route changes.
      return route.continue(remap && reopened ? { url: new URL(other, req.url()).href } : {});
    });
    expect((await invoke(page, "sync", key)).error).toBe("transport_error");
    const initial = await request.get(url);
    const id = initial.headers()["x-stow-save-id"];
    expect(id).toBeTruthy();
    expect(await initial.text()).toBe(body);
    const target = remap ? other : url;
    const competitor = await request.put(target, {
      data: "A", headers: {
        ...(remap ? { "if-none-match": "*" } : { "if-match": remoteETag }),
        "x-stow-save-id": "other-writer", "x-stow-metadata": JSON.stringify({ revision: "X" }),
      },
    });
    expect(competitor.status()).toBe(200);
    expect(competitor.headers().etag).toBe(remoteETag);
    expect(JSON.parse((await request.get(target)).headers()["x-stow-metadata"])).toEqual({ revision: "X" });
    reopened = true;
    await reloadHarness(page);
    expect((await invoke(page, "status", key)).hasUncertainWrite).toBe(true);
    expect(writes).toHaveLength(1);
    expect(await invoke(page, "sync", key)).toMatchObject({ pending: false, hasUncertainWrite: false });
    expect(writes).toEqual([[remoteETag, id, body], [remoteETag, id, body]]);
    const final = await request.get(target);
    expect(await final.text()).toBe(body);
    expect(final.headers()["x-stow-save-id"]).toBe(id);
    expect(JSON.parse(final.headers()["x-stow-metadata"])).toEqual({ revision: "B" });
  });
}

for (const applied of [false, true]) {
  test(`single writer reselects retained B before retry, lost ${applied ? "reply" : "request"}`, async ({ page, context, request }) => {
    await openHarness(page);
    const key = testKey();
    const url = `/api/object?key=${encodeURIComponent(key)}`;
    await invoke(page, "save", key, "A");
    const { remoteETag } = await invoke(page, "sync", key);
    expect(remoteETag).toBeTruthy();
    await context.setOffline(true);
    const b = await invoke(page, "save", key, "B");
    expect(b.status).toMatchObject({ pending: true, hasUncertainWrite: false, remoteETag });
    await context.setOffline(false);
    await reloadHarness(page);
    expect(await invoke(page, "read", key)).toMatchObject({ text: "B", version: b.version });
    expect((await remoteStats(request, key)).writes).toBe(1);

    const puts = [];
    await page.route("**/api/object?*", async (route) => {
      const req = route.request();
      if (req.method() !== "PUT") return route.continue();
      puts.push([new URL(req.url()).searchParams.get("key"), req.postData(), req.headers()["if-match"],
        req.headers()["if-none-match"], req.headers()["x-stow-save-id"]]);
      if (puts.length > 1) return route.continue();
      if (applied) expect((await route.fetch()).status()).toBe(200);
      await route.abort("connectionreset");
    });
    expect((await invoke(page, "sync", key)).error).toBe("transport_error");
    const c = await invoke(page, "save", key, "C");
    await reloadHarness(page);
    expect(await invoke(page, "status", key)).toMatchObject({
      currentVersionId: c.version.id, pending: true, hasUncertainWrite: true, remoteETag,
    });
    expect(puts).toHaveLength(1);
    expect(await (await request.get(url)).text()).toBe(applied ? "B" : "A");

    // Only safe with one editor and a fixed authorized target. Verify the
    // selection before sync, then restore C without publishing it.
    expect(await invoke(page, "undo", key)).toMatchObject({ text: "B", version: b.version });
    expect(await invoke(page, "sync", key)).toMatchObject({
      currentVersionId: b.version.id, pending: false, hasUncertainWrite: false,
    });
    expect(await invoke(page, "redo", key)).toMatchObject({ text: "C", version: c.version, status: { pending: true } });
    const remote = await request.get(url);
    expect(await remote.text()).toBe("B");
    const id = remote.headers()["x-stow-save-id"];
    expect(id).toBeTruthy();
    expect(puts).toEqual(Array(applied ? 1 : 2).fill([key, "B", remoteETag, undefined, id]));
    expect((await remoteStats(request, key)).writes).toBe(2);
  });
}

test("a lost response after remote commit reconciles across page reload without another write", async ({ page, request }) => {
  await openHarness(page); const key = testKey();
  await invoke(page, "save", key, "committed remotely");
  await page.route("**/api/object?*", async (route) => {
    if (route.request().method() !== "PUT") return route.continue();
    const response = await route.fetch(); expect(response.ok()).toBe(true);
    await route.abort("connectionreset");
  });
  expect((await invoke(page, "sync", key)).error).toBe("transport_error");
  await page.unroute("**/api/object?*");
  await reloadHarness(page);
  expect((await invoke(page, "status", key)).hasUncertainWrite).toBe(true);
  expect((await invoke(page, "sync", key)).pending).toBe(false);
  expect((await remoteStats(request, key)).writes).toBe(1);
});

test("an aborted IndexedDB acknowledgement recovers the real remote receipt after reload", async ({ page, request }) => {
  await openHarness(page); const key = testKey();
  await invoke(page, "save", key, "remote success, local acknowledgement interrupted");
  await page.evaluate(() => window.qa.abortNextAcknowledgement());
  expect((await invoke(page, "sync", key)).error).toBe("persistence_error");
  await reloadHarness(page);
  expect((await invoke(page, "sync", key)).pending).toBe(false);
  expect((await remoteStats(request, key)).writes).toBe(1);
});

test("two isolated browser stores compete for one remote ETag and exactly one wins", async ({ page, context }) => {
  await openHarness(page); const key = testKey();
  await invoke(page, "save", key, "base"); await invoke(page, "sync", key);
  const second = await context.newPage(); await openHarness(second);
  expect((await invoke(second, "read", key)).text).toBe("base");
  await invoke(page, "save", key, "writer one"); await invoke(second, "save", key, "writer two");
  const results = await Promise.all([invoke(page, "sync", key), invoke(second, "sync", key)]);
  expect(results.filter((result) => result.pending === false)).toHaveLength(1);
  expect(results.filter((result) => result.error === "conflict")).toHaveLength(1);
  expect((await invoke(page, "read", key)).text).toBe("writer one");
  expect((await invoke(second, "read", key)).text).toBe("writer two");
});

test("an existing remote key conflicts with an offline-created file, and explicit adoption retains undo", async ({ page, request }) => {
  await openHarness(page); const key = testKey();
  expect((await request.post(`/api/other-edit?key=${encodeURIComponent(key)}`)).ok()).toBe(true);
  await invoke(page, "save", key, "offline-created edit");
  expect((await invoke(page, "sync", key)).error).toBe("conflict");
  expect((await invoke(page, "read", key)).text).toBe("offline-created edit");
  expect((await invoke(page, "adoptRemote", key)).status.pending).toBe(false);
  expect((await invoke(page, "undo", key)).text).toBe("offline-created edit");
  expect((await invoke(page, "sync", key)).pending).toBe(false);
});

test("HTTP 403 remains a failed read rather than a missing file", async ({ page }) => {
  await openHarness(page); const key = testKey();
  await page.route("**/api/object?*", (route) => route.fulfill({ status: 403 }));
  expect((await invoke(page, "read", key)).error).toBe("transport_error");
  await page.unroute("**/api/object?*");
  expect((await invoke(page, "status", key)).error).toBe("not_found");
});

test("direct Railway requests exercise CORS, conditional headers and exposed receipt metadata", async ({ page }) => {
  test.skip(process.env.STOW_BROWSER_ALLOW_LIVE !== "1", "Direct provider qualification requires the live Railway profile");
  page.on("console", (message) => {
    if (message.type() === "error") process.stdout.write(`Browser: ${message.text().replace(/https?:\/\/[^\s]+/g, "[URL]")}\n`);
  });
  await openHarness(page, { direct: true }); const key = testKey();
  await invoke(page, "save", key, "direct browser bytes", { contentType: "text/plain", metadata: { purpose: "direct-cors" } });
  expect(await invoke(page, "sync", key)).toMatchObject({ pending: false });
  const second = await page.context().newPage(); await openHarness(second, { direct: true });
  const fetched = await invoke(second, "read", key);
  expect(fetched.text).toBe("direct browser bytes"); expect(fetched.version.metadata).toEqual({ purpose: "direct-cors" });
  await invoke(second, "save", key, "remote writer"); expect((await invoke(second, "sync", key)).pending).toBe(false);
  await invoke(page, "save", key, "stale direct browser edit");
  expect((await invoke(page, "sync", key)).error).toBe("conflict");
  expect((await invoke(page, "read", key)).text).toBe("stale direct browser edit");
});
