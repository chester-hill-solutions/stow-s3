import { fromBase64 } from '@chester-hill-solutions/encoding/codecs';
import { Dialog, DialogTitle } from '../explorer/ui/dialog';
import { useEffect, useState } from 'react';
import { Button } from '../src/workspace/ui/button';
import { Textarea } from '../explorer/ui/textarea';
import type { Entry } from '../explorer/data';

export async function api<T>(op: string, args: Record<string, string> = {}): Promise<T> {
  const response = await fetch('/', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ op, ...args }),
  });
  const result = await response.json();
  if (response.status === 401 && op !== 'save' && op !== 'resolve') location.reload();
  if (!response.ok) throw new Error(result.error || 'Request failed.');
  return result;
}

export function FileActions({
  item,
  dir,
  editable,
  refresh,
}: {
  item: Entry;
  dir: string;
  editable: boolean;
  refresh: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [draft, setDraft] = useState<{ text: string; token: string; key: string }>();
  const [uncertain, setUncertain] = useState(false);
  const [conflict, setConflict] = useState(false);
  useEffect(() => {
    if (!draft) return;
    function warn(e: BeforeUnloadEvent) {
      e.preventDefault();
      e.returnValue = true;
    }
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [!!draft]);
  const path = item.path;
  async function act(op: string) {
    setBusy(true);
    setError('');
    try {
      if (op === 'read') {
        const { contents } = await api<{ contents: { text?: string; blob?: string }[] }>('read', {
          dir,
          uri: item.uri,
        });
        const data = contents[0];
        const link = document.createElement('a');
        const bytes = data.text ?? new Uint8Array(fromBase64(data.blob!));
        link.href = URL.createObjectURL(new Blob([bytes], { type: 'application/octet-stream' }));
        link.download = item.name;
        link.click();
        setTimeout(() => URL.revokeObjectURL(link.href), 30000);
      } else if (op === 'observe') {
        const key = crypto.randomUUID();
        const result = await api<{ text: string; token: string }>(op, { dir, path, key });
        setDraft({ ...result, key });
      } else if (draft) {
        if (op === 'discard') {
          // A prior save or an expired editor may already have consumed the handle.
          await api(op, { dir, path, key: draft.key, token: draft.token });
          setDraft(undefined);
          setConflict(false);
          setUncertain(false);
          return;
        }
        if (op === 'save' && new TextEncoder().encode(draft.text).length > 65536) {
          setError('Keep your changes under 64 KiB.');
          return;
        }
        const { outcome } = await api<{ outcome: string }>(op, { dir, path, ...draft });
        if (outcome === 'committed') return refresh();
        if (op === 'save' && ['not_committed', 'conflict', 'invalid_observation'].includes(outcome)) {
          setConflict(true);
          setError('Changes were not saved. Copy your edits before reopening the file.');
        } else setUncertain(true);
      }
    } catch (e) {
      if (op === 'save' || op === 'resolve') setUncertain(true);
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  if (item.size > 65536) return <p>Ask the administrator for a larger export.</p>;
  return (
    <>
      <Button variant="outline" size="touch" isDisabled={busy} onPress={() => act('read')}>
        Download
      </Button>
      {editable && !draft && (
        <Button size="touch" isDisabled={busy} onPress={() => act('observe')}>
          Edit text
        </Button>
      )}
      {draft && (
        <Dialog isOpen isKeyboardDismissDisabled isDismissable={false} showCloseButton={false}>
          <DialogTitle>Edit {item.name}</DialogTitle>
          <label htmlFor="draft">Working copy · up to 64 KiB</label>
          <Textarea
            id="draft"
            rows={9}
            value={draft.text}
            readOnly={busy || uncertain}
            onChange={(e) => setDraft({ ...draft, text: e.target.value })}
          />
          {uncertain ? (
            <>
              <p role="alert">
                Save unconfirmed. Keep the draft and resolve this request before editing again.
              </p>
              <code>{draft.key}</code>
              <Button size="touch" isDisabled={busy} onPress={() => act('resolve')}>
                Resolve save
              </Button>
            </>
          ) : (
            <>
              <Button size="touch" isDisabled={busy || conflict} onPress={() => act('save')}>
                Save changes
              </Button>
              <Button
                size="touch"
                isDisabled={busy}
                variant="outline"
                onPress={() => act('discard')}
              >
                Discard draft
              </Button>
            </>
          )}
          {error && <p role="alert">{error}</p>}
          {uncertain && (
            <Button
              size="touch"
              variant="outline"
              isDisabled={busy}
              onPress={() => act('discard')}
            >
              Close after copying draft and key
            </Button>
          )}
        </Dialog>
      )}
      {!draft && error && <p role="alert">{error}</p>}
    </>
  );
}
