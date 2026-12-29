import { useState } from 'react';
import { Check, Copy } from 'lucide-react';
import { Button } from '../src/workspace/ui/button';
import { size, useRead, savedFile, fileUri, type Scope, type Entry, type Workspace } from './data';

export function Cleanup({ ws, count }: { ws: Workspace; count?: number }) {
  const expiry = !ws.has_ttl
    ? 'No expiry'
    : ws.expires_in_seconds <= 0
      ? 'TTL elapsed'
      : `Expires after ${ws.ttl_seconds} seconds idle`;
  return (
    <details className="lifecycle">
      <summary>Before cleanup</summary>
      <p>
        {ws.owned ? 'Stow-owned' : 'Adopted'} · {expiry}
      </p>
      <p>
        {ws.readable
          ? 'Working directory present. Prune skips it.'
          : 'Directory unavailable. Check mounts and permissions before treating it as missing. Prune can remove a missing registration and its checkpoints.'}
      </p>
      <p>
        {ws.owned
          ? 'Collect can delete expired work. Destroy targets the selected workspace. Both remove the working directory and its checkpoints.'
          : 'Collection skips adopted work. Prune skips missing adopted directories unless explicitly included.'}
      </p>
      <p>
        {count === undefined ? 'Checkpoint count unavailable.' : `Associated checkpoints: ${count}.`} Check
        live sessions and recovery holds. Verify a separate restore before removing anything.
      </p>
    </details>
  );
}

export function CopyReference({ uri, label = 'Copy reference' }: { uri: string; label?: string }) {
  const [result, setResult] = useState('');
  return (
    <>
      <Button
        variant="outline"
        size="touch"
        onPress={async () => {
          try {
            await navigator.clipboard.writeText(uri);
            setResult('Copied');
          } catch {
            setResult('Select and copy below.');
          }
        }}
      >
        {result === 'Copied' ? <Check /> : <Copy />}
        {label}
      </Button>
      <span role="status">{result}</span>
      {result && result !== 'Copied' && <code>{uri}</code>}
    </>
  );
}

type Contents = { text?: string; binary?: boolean };
function Text({ data }: { data: Contents }) {
  if (data.binary) return <p>Binary file · No text preview. Use a file reader to inspect the bytes.</p>;
  return data.text ? <pre tabIndex={0}>{data.text}</pre> : <p>Empty file</p>;
}

export function Preview({
  scope,
  uri,
  bytes,
  item,
}: {
  scope: Scope;
  uri: string;
  bytes: number;
  item?: Entry;
}) {
  const large = bytes > 65536;
  const { data, error } = useRead<Contents>(large ? null : { op: 'read', ...scope, uri });
  const [compare, setCompare] = useState(false);
  const live = useRead<Contents>(
    compare && item && scope.workspace
      ? {
          op: 'read',
          workspace: scope.workspace,
          uri: fileUri(scope.workspace, '', item.path),
        }
      : null,
  );
  if (large)
    return (
      <>
        <p>Preview limited to 64 KiB. This file is {size(bytes)}.</p>
        {scope.checkpoint && item?.range_uri && <SavedDownload scope={scope} item={item} />}
      </>
    );
  if (error) return <p role="alert">{error}</p>;
  if (!data) return <p role="status">Reading…</p>;
  return (
    <>
      <Text data={data} />
      {item &&
        scope.checkpoint &&
        !data.binary &&
        (compare ? (
          <>
            <h3>Working file</h3>
            {live.error ? (
              <p role="alert">
                Working file unavailable. Check whether the file still exists and fits the preview limit.
              </p>
            ) : !live.data ? (
              <p role="status">Reading working file…</p>
            ) : (
              <>
                <p>
                  {live.data.text === data.text
                    ? 'Text matches this checkpoint.'
                    : 'Contents differ from this checkpoint.'}
                </p>
                <Text data={live.data} />
              </>
            )}
          </>
        ) : (
          <Button size="touch" variant="outline" onPress={() => setCompare(true)}>
            Compare working file
          </Button>
        ))}
    </>
  );
}

function SavedDownload({ scope, item }: { scope: Scope; item: Entry }) {
  const [state, setState] = useState('');
  if (item.size > 4 * 1024 * 1024)
    return <p>Restore this checkpoint to a fresh directory to inspect files over 4 MiB.</p>;
  return (
    <>
      <Button
        size="touch"
        variant="outline"
        isDisabled={state === 'Verifying…'}
        onPress={async () => {
          setState('Verifying…');
          try {
            const bytes = await savedFile(scope, item);
            const link = document.createElement('a');
            link.download = item.name;
            link.href = URL.createObjectURL(new Blob([bytes], { type: 'application/octet-stream' }));
            link.click();
            setTimeout(() => URL.revokeObjectURL(link.href), 30000);
            setState('Saved file verified.');
          } catch {
            setState('Verification failed. Refresh or restore separately.');
          }
        }}
      >
        Download saved file
      </Button>
      <span role="status">{state}</span>
    </>
  );
}
