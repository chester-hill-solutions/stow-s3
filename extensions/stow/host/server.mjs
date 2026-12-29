import { resolve, join, dirname } from 'node:path';
import { realpathSync, statSync, mkdirSync, existsSync } from 'node:fs';
import { securityHeaders } from '@chester-hill-solutions/security-headers';
import { hashOpaqueToken } from '@chester-hill-solutions/auth';
import { accounts, Denied, requireAccess } from './access.mjs';
import { native } from './native.mjs';

async function start() {
  process.umask(0o077);
  const { STOW_ORIGIN, STOW_REGISTRY, STOW_WORKSPACE, STOW_STATE, STOW_PORT = '7421' } = process.env;
  requireAccess(
    STOW_ORIGIN && STOW_REGISTRY && STOW_WORKSPACE && STOW_STATE,
    'Set STOW_ORIGIN, STOW_REGISTRY, STOW_WORKSPACE and STOW_STATE. See docs/guides/self-hosted-explorer.md.',
  );
  const url = new URL(STOW_ORIGIN);
  const tls = url.protocol === 'https:';
  requireAccess(
    url.origin === STOW_ORIGIN && (tls || url.origin === `http://127.0.0.1:${STOW_PORT}`),
    'Use an exact HTTPS origin or the loopback HTTP origin for this port.',
  );
  const registry = realpathSync(STOW_REGISTRY);
  const binary = resolve(process.env.STOW_BIN ?? join(dirname(Bun.main), 'stow-s3'));
  const files = await native(binary, registry, STOW_WORKSPACE);
  const root = realpathSync(files.root);
  const init = process.argv[2] === '--init';
  if (init) mkdirSync(STOW_STATE, { mode: 0o700, recursive: true });
  const state = realpathSync(STOW_STATE);
  requireAccess(
    [root, registry].every((dir) => state !== dir && !state.startsWith(dir + '/')) &&
      !(statSync(state).mode & 0o077),
    'Use a private state directory outside storage (mode 0700).',
  );
  const file = join(state, 'accounts.sqlite');
  const binding = JSON.stringify([url.origin, registry, files.workspace, root]);
  if (init) {
    requireAccess(!existsSync(file) && process.argv[3], 'Use --init EMAIL once with a new state directory.');
    requireAccess(!process.stdin.isTTY, 'Pipe a private password to stdin for initialization.');
    await accounts(file, binding, {
      email: process.argv[3],
      password: (await Bun.stdin.text()).replace(/\r?\n$/, ''),
    });
    console.log('Administrator created. Start again without --init.');
    return;
  }
  requireAccess(existsSync(file), 'Initialize the access database with --init EMAIL first.');
  const store = await accounts(file, binding);
  const editing = process.env.STOW_COORDINATION === 'host_quiesced';
  const name = tls ? '__Host-stow' : 'stow-local';
  const cookie = (value) =>
    `${name}=${value}; HttpOnly; Path=/; SameSite=Strict; Max-Age=${value ? 28800 : 0}${tls ? '; Secure' : ''}`;
  const headers = {
    ...securityHeaders({
      csp: `default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; connect-src 'self'; img-src data:; style-src 'unsafe-inline'; script-src 'sha256-${HOST_SHA}'`,
      frameOptions: 'DENY',
      referrerPolicy: 'no-referrer',
      hsts: tls ? { includeSubDomains: false } : false,
    }),
    'Cache-Control': 'no-store',
  };
  const response = (value, status = 200, session) =>
    Response.json(value, {
      status,
      headers: session === undefined ? headers : { ...headers, 'Set-Cookie': cookie(session) },
    });

  // A small single-host admission limit, also bounding expensive password verification.
  let windowStart = 0,
    attempts = 0;
  function canEdit(digest, dir) {
    const user = store.identity(digest);
    return user && store.allowed(user, dir, 'save');
  }

  async function handle(input, digest, signal) {
    signal.throwIfAborted();
    const { op, dir } = input;
    if (op === 'login') {
      if (Date.now() - windowStart >= 60000) {
        attempts = 0;
        windowStart = Date.now();
      }
      requireAccess(++attempts <= 20, 'Too many sign-in attempts. Wait one minute.');
      const key = await store.transaction(() => store.login(input));
      store.logout(digest);
      await files.closeDrafts(canEdit);
      return response({}, 200, key);
    }
    if (op === 'logout') {
      store.logout(digest);
      await files.closeDrafts(canEdit);
      return response({}, 200, '');
    }
    const edit = ['observe', 'save', 'resolve', 'discard'].includes(op);
    // Sessions can expire without a logout or grant change. Reclaim their
    // observations before admitting the next editor, even across directories.
    if (edit) await files.closeDrafts(canEdit);
    const user = store.identity(digest);
    if (op === 'profile')
      return response({ user: store.profile(user), editing, workspace: user ? files.workspace : undefined });
    if (!user) return response({ error: 'Sign in again.' }, 401);
    if (op === 'read') {
      requireAccess(store.allowed(user, dir, 'read'));
      return response(await files.read(dir, input.uri));
    }
    if (edit) {
      requireAccess(editing && store.allowed(user, dir, 'save'));
      return response(await files.edit(input, digest, signal));
    }
    requireAccess(store.manager(user));
    requireAccess(
      editing || input.role !== 'editor',
      'Enable coordinated editing before granting this role.',
    );
    if (op === 'invite') {
      requireAccess(dir && dir !== '.', 'Choose a subdirectory to share.');
      await files.read(dir);
    }
    const result = await store.transaction(() => store.manage(user, input));
    if (op === 'role' || op === 'revoke') await files.closeDrafts(canEdit);
    return response(result);
  }

  let tail = Promise.resolve(),
    queued = 0;
  const server = Bun.serve({
    hostname: '127.0.0.1',
    port: Number(STOW_PORT),
    maxRequestBodySize: 450000,
    idleTimeout: 30,
    async fetch(request) {
      if (request.headers.get('host') !== url.host || new URL(request.url).pathname !== '/')
        return response({}, 404);
      if (request.method === 'GET')
        return new Response(HOST_HTML, {
          headers: { ...headers, 'Content-Type': 'text/html; charset=utf-8' },
        });
      if (
        request.method !== 'POST' ||
        request.headers.get('origin') !== url.origin ||
        request.headers.get('content-type') !== 'application/json'
      )
        return response({}, 403);
      const digest = hashOpaqueToken(new Bun.CookieMap(request.headers.get('cookie') ?? '').get(name) ?? '');
      try {
        const body = await request.json();
        if (!body || typeof body.op !== 'string') return response({}, 400);
        if (queued >= 16) return response({ error: 'Busy. Try again shortly.' }, 503);
        queued++;
        const result = tail.then(() => handle(body, digest, request.signal));
        tail = result
          .then(
            () => {},
            () => {},
          )
          .finally(() => {
            queued--;
          });
        return await result;
      } catch (error) {
        if (error instanceof Denied) return response({ error: error.message }, 403);
        return response({ error: 'Request unavailable. Check access and storage, then refresh.' }, 400);
      }
    },
  });
  async function shutdown() {
    await server.stop(true);
    await tail;
    await files.closeDrafts();
  }
  process.once('SIGINT', shutdown);
  process.once('SIGTERM', shutdown);
  console.log(`Stow Explorer listening on 127.0.0.1:${server.port} for ${url.origin}`);
}

start().catch((error) => {
  console.error(
    error instanceof Denied
      ? error.message
      : 'Cannot open Stow host. Check configuration, workspace and state directory.',
  );
  process.exitCode = 1;
});
