import { useEffect, useState } from 'react';
import { fromBase64, toBase64Url } from '@chester-hill-solutions/encoding/codecs';
import { updateSearchParams } from '@chester-hill-solutions/search-params';
import { formatDate } from '@chester-hill-solutions/datetime';
import type { WorkspaceEntry, WorkspacePage, ResourceContent } from '../src/workspace/types';

export type Workspace = {
  id: string;
  dir: string;
  bucket: string;
  last_used: string;
  readable: boolean;
  owned: boolean;
  has_ttl: boolean;
  ttl_seconds: number;
  expires_in_seconds: number;
};
export type Catalog = { results: Workspace[]; bucket?: string; registry_dir?: string };
export type Checkpoint = {
  id: string;
  created: string;
  parent_id: string;
  files: number;
  objects: number;
  bytes: number;
};
export type History = { items: Checkpoint[]; partial: boolean };
export type Entry = WorkspaceEntry & { mimeType?: string; range_uri?: string };
type Side = {
  size: number;
  sha256: string;
  mode?: number;
  content_type?: string;
  metadata?: Record<string, string>;
};
type Change = { kind: string; path?: string; bucket?: string; key?: string; from?: Side; to?: Side };
export type Changes = { entries: Record<string, Change>[]; next_cursor?: string; outcome: string };
export type Scope = { workspace?: string; checkpoint?: string; dir?: string };
type Params = Record<string, string | undefined>;

// The launch fragment is never sent with an HTTP request or copied into a resource reference.
const launch = new URLSearchParams(location.hash.slice(1));
const token = launch.get('token') ?? sessionStorage.getItem('explorer');
if (launch.has('token') && !launch.has('invite')) {
  sessionStorage.setItem('explorer', token ?? '');
  history.replaceState(null, '', location.pathname);
}

export function remember(workspace: string) {
  const params = updateSearchParams(new URLSearchParams(location.search), { workspace });
  history.replaceState(null, '', `?${params}`);
}

export function date(value: string) {
  return `${formatDate(value, 'short')} · ${formatDate(value, 'time')}`;
}

export function size(n: number) {
  if (n < 1024) return `${n} B`;
  const i = Math.min(4, Math.floor(Math.log(n) / Math.log(1024)));
  return `${Number((n / 1024 ** i).toFixed(1))} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][i]}`;
}

async function request<T>(params: Params, signal: AbortSignal): Promise<T> {
  const shared = params.dir !== undefined;
  const response = await fetch(shared ? '/' : '/read', {
    method: 'POST',
    signal,
    headers: { ...(!shared && { Authorization: `Bearer ${token}` }), 'Content-Type': 'application/json' },
    body: JSON.stringify(params),
  });
  if (shared && response.status === 401) location.reload();
  if (shared && !response.ok)
    throw new Error('Folder access or listing unavailable. Refresh to check your permissions.');
  if (response.status === 403) throw new Error('Open the private link printed by stow-s3 ui to reconnect.');
  if (!response.ok)
    throw new Error('Storage unavailable. Check the selected workspace or bucket and refresh.');
  const body = await response.json();
  if (body.error || body.result?.isError || (body.outcome && body.outcome !== 'ok'))
    throw new Error('This item is unavailable or the listing has expired. Refresh to try again.');
  return body.result?.structuredContent ?? body.result ?? body;
}

export function fileUri(workspace: string, checkpoint: string, path: string) {
  const encoded = toBase64Url(new TextEncoder().encode(path));
  const base = `stow://workspaces/${workspace}`;
  return checkpoint ? `${base}/checkpoints/${checkpoint}/files/${encoded}` : `${base}/files/${encoded}`;
}

type Listing = { items: Entry[]; next?: string; more?: boolean };
async function load(params: Params, signal: AbortSignal) {
  if (params.op === 'objects') {
    const page = await request<{ items: Entry[]; next_cursor?: string }>(params, signal);
    return {
      items: page.items.map((item) => ({ ...item, kind: 'file', path: item.name })),
      next: page.next_cursor,
    };
  }
  if (params.op !== 'read') return request(params, signal);
  const { contents } = await request<{ contents: ResourceContent[] }>(params, signal);
  const content = contents[0];
  if (params.view === 'directory') {
    const page: WorkspacePage = JSON.parse(content.text ?? '');
    return { items: page.entries, next: page.page.next_uri, more: page.observation_complete === false };
  }
  if (content.text !== undefined) return { text: content.text };
  if (content.blob === undefined) throw new Error('No content returned.');
  try {
    const text = new TextDecoder('utf-8', { fatal: true }).decode(fromBase64(content.blob));
    if (!text.includes('\0')) return { text };
  } catch {
    /* Non-UTF-8 data has a metadata-only preview. */
  }
  return { binary: true };
}

type Result<T> = { data?: T; error?: string };
export function useRead<T>(params: Params | null): Result<T> {
  const key = JSON.stringify(params);
  const [result, setResult] = useState<Result<T> & { key: string }>({ key: '' });
  useEffect(() => {
    if (key === 'null') return;
    const abort = new AbortController();
    load(JSON.parse(key), abort.signal)
      .then((data) => {
        if (!abort.signal.aborted) setResult({ key, data: data as T });
      })
      .catch((error) => {
        if (!abort.signal.aborted)
          setResult({
            key,
            error:
              error instanceof TypeError
                ? 'Connection lost. Check that Stow is running, then refresh.'
                : error.message,
          });
      });
    return () => abort.abort();
  }, [key]);
  return key === result.key ? result : {};
}

export function useListing(scope: Scope, cursor: string, prefix: string, directory: string) {
  const { workspace, checkpoint } = scope;
  const base = `stow://workspaces/${workspace}`;
  const root = checkpoint ? `${base}/checkpoints/${checkpoint}/tree/v1/Lg` : `${base}/tree-pages/v1/Lg`;
  return useRead<Listing>(
    workspace
      ? {
          op: 'read',
          ...scope,
          uri: cursor || directory || (scope.dir ? undefined : root),
          view: 'directory',
        }
      : { op: 'objects', cursor, prefix },
  );
}

type Window = {
  workspace_id: string;
  checkpoint_id: string;
  path: string;
  sha256: string;
  manifest_sha256: string;
  size: number;
  offset: number;
  length: number;
  text?: string;
  blob_base64?: string;
  next_uri?: string;
};

// Follow only the checkpoint's own continuation, and verify the complete file before offering it.
export async function savedFile(scope: Scope, item: Entry) {
  if (!scope.checkpoint || !item.range_uri || item.size > 4194304) throw new Error('Outside download limit');
  const bytes = new Uint8Array(item.size);
  let offset = 0,
    sha = '',
    manifest = '';
  let uri: string | undefined = item.range_uri;
  const signal = AbortSignal.timeout(60000);
  while (uri) {
    const response: { contents: ResourceContent[] } = await request({ op: 'read', ...scope, uri }, signal);
    const part: Window = JSON.parse(response.contents[0].text!);
    const chunk =
      part.text === undefined ? fromBase64(part.blob_base64!) : new TextEncoder().encode(part.text);
    if (!offset) {
      sha = part.sha256;
      manifest = part.manifest_sha256;
    }
    if (
      part.workspace_id !== scope.workspace ||
      part.checkpoint_id !== scope.checkpoint ||
      part.path !== item.path ||
      part.size !== item.size ||
      part.offset !== offset ||
      !chunk.length ||
      part.length !== chunk.length ||
      sha !== part.sha256 ||
      manifest !== part.manifest_sha256
    )
      throw new Error('Inconsistent saved range');
    bytes.set(chunk, offset);
    offset += chunk.length;
    uri = part.next_uri;
  }
  const digest = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', bytes)), (b) =>
    b.toString(16).padStart(2, '0'),
  ).join('');
  if (offset !== bytes.length || sha !== digest) throw new Error('Incorrect saved file digest');
  return bytes;
}
