import { useState } from 'react';
import { Button } from '../src/workspace/ui/button';
import { Input } from '../explorer/ui/input';
import { NativeSelect } from '../explorer/ui/native-select';
import { date } from '../explorer/data';
import { api } from './files';

type Folder = { dir: string; role: string };
type Member = Folder & { id: string; email: string };
export type User = {
  email: string;
  admin?: boolean;
  folders: Folder[];
  members: Member[];
  pending: (Member & { expires: number })[];
};

export function Access({
  user,
  initial,
  editing,
  reload,
}: {
  user: User;
  initial: string;
  editing: boolean;
  reload: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [invite, setInvite] = useState<{ url: string; email: string; id: string }>();
  const [copied, setCopied] = useState(false);
  const [confirm, setConfirm] = useState('');
  async function change(op: string, args: Record<string, string>) {
    setBusy(true);
    setError('');
    setCopied(false);
    setConfirm('');
    try {
      const data = await api<{ invite: string; token: string; email: string }>(op, args);
      if (op === 'invite') {
        const hash = new URLSearchParams({ invite: data.invite, token: data.token });
        setInvite({ url: `${location.origin}/#${hash}`, email: data.email, id: data.invite });
      } else if (args.id === invite?.id) setInvite(undefined);
      await reload();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  const options = (
    <>
      <option value="reader">Reader</option>
      <option value="editor" disabled={!editing}>
        Editor
      </option>
    </>
  );
  return (
    <main id="main" className="access">
      <p className="eyebrow">Administration</p>
      <h1>Folder access</h1>
      <p>
        Readers can browse and download working files. Editors can also change existing text files. Each grant
        includes subfolders. Overlapping grants add access.
      </p>
      {!editing && <p>Editing is off on this host. Only reader invitations are available.</p>}
      <form
        className="grant"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          void change('invite', {
            email: String(data.get('email')),
            dir: String(data.get('dir')),
            role: String(data.get('role')),
          });
        }}
      >
        <label htmlFor="recipient">
          Recipient email
          <Input id="recipient" type="email" size="touch" name="email" required autoComplete="off" />
        </label>
        <label htmlFor="folder">
          Folder from workspace root
          <Input
            id="folder"
            name="dir"
            size="touch"
            required
            defaultValue={initial}
            placeholder="reports/team"
          />
        </label>
        <label htmlFor="role">
          Role
          <NativeSelect id="role" name="role" size="touch">
            {options}
          </NativeSelect>
        </label>
        <Button type="submit" size="touch" isDisabled={busy}>
          Create invitation
        </Button>
      </form>
      <p className="hint">A new invitation replaces a pending link for the same person and folder.</p>
      {error && <p role="alert">{error}</p>}
      {invite && user.pending.some((i) => i.id === invite.id) && (
        <section className="delivery">
          <h2>Send privately to {invite.email}</h2>
          <p>
            This one-time link expires in 24 hours. Anyone with the link and email could claim a new account.
          </p>
          <div className="row">
            <Button
              size="touch"
              onPress={async () => {
                try {
                  await navigator.clipboard.writeText(invite.url);
                  setCopied(true);
                } catch {
                  setError('Select and copy the link below.');
                }
              }}
            >
              {copied ? 'Copied' : 'Copy invitation'}
            </Button>
            <a
              href={`mailto:${encodeURIComponent(invite.email)}?subject=Stow%20folder%20invitation&body=${encodeURIComponent(`Open your Stow folder invitation within 24 hours:\n${invite.url}`)}`}
            >
              Open email draft
            </a>
            <Button size="touch" variant="ghost" onPress={() => setInvite(undefined)}>
              Hide link
            </Button>
          </div>
          <code>{invite.url}</code>
        </section>
      )}
      <div className="row">
        <h2>Pending invitations</h2>
        <Button
          size="touch"
          variant="outline"
          isDisabled={busy}
          onPress={async () => {
            try {
              setBusy(true);
              await reload();
              setError('');
            } catch {
              setError('Cannot refresh access. Try again.');
            } finally {
              setBusy(false);
            }
          }}
        >
          Refresh access
        </Button>
      </div>
      {!user.pending.length && <p>No pending invitations.</p>}
      {user.pending.map((i) => (
        <div className="row" key={i.id}>
          <div>
            <strong>{i.email}</strong>
            <p>
              {i.dir} · {i.role} · expires {date(new Date(i.expires).toISOString())}
            </p>
          </div>
          <Button
            size="touch"
            variant="outline"
            isDisabled={busy}
            onPress={() => change('cancel', { dir: i.dir, id: i.id })}
          >
            Cancel invitation
          </Button>
        </div>
      ))}
      <h2>Members</h2>
      {!user.members.length && <p>People appear here when they accept an invitation.</p>}
      {user.members.map((m) => (
        <div className="row" key={m.id}>
          <div>
            <strong>{m.email}</strong>
            <p>{m.dir}</p>
          </div>
          <NativeSelect
            size="touch"
            aria-label={`Role for ${m.email} in ${m.dir}`}
            value={m.role}
            disabled={busy}
            onChange={(e) => change('role', { id: m.id, role: e.target.value })}
          >
            {options}
          </NativeSelect>
          {confirm === m.id ? (
            <>
              <p>Remove this grant and sign out all their sessions? Other grants remain.</p>
              <Button size="touch" isDisabled={busy} onPress={() => change('revoke', { id: m.id })}>
                Confirm removal
              </Button>
              <Button size="touch" variant="ghost" onPress={() => setConfirm('')}>
                Keep access
              </Button>
            </>
          ) : (
            <Button size="touch" variant="outline" isDisabled={busy} onPress={() => setConfirm(m.id)}>
              Remove access
            </Button>
          )}
        </div>
      ))}
    </main>
  );
}
