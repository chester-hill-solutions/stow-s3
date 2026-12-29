import { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { FolderOpen, RefreshCw } from 'lucide-react';
import { Button } from '../src/workspace/ui/button';
import { UiI18nProvider } from '../src/workspace/ui/i18n';
import { Input } from '../explorer/ui/input';
import { Browser } from '../explorer/views';
import { Access, type User } from './access';
import { api, FileActions } from './files';
import wordmark from '../../../site/assets/wordmark.svg';
import artwork from '../../../site/assets/storage-hero.svg';

const invitation = new URLSearchParams(location.hash.slice(1));
if (location.hash) history.replaceState(null, '', '/');
type Profile = { user: User | null; editing: boolean; workspace?: string };

function Login() {
  const invited = invitation.has('invite');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  return (
    <main id="main" className="empty">
      <section>
        <p className="eyebrow">Stow Explorer</p>
        <h1>{invited ? 'Accept invitation' : 'Sign in'}</h1>
        <p>
          {invited
            ? 'Use the invited email address. Choose a password for a new account, or enter your existing password.'
            : 'Sign in to view your folders. Ask the administrator for an invitation to get started.'}
        </p>
        <form
          className="login"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            setError('');
            const data = new FormData(e.currentTarget);
            try {
              await api('login', {
                email: String(data.get('email')),
                password: String(data.get('password')),
                ...(invited
                  ? { invite: invitation.get('invite')!, token: invitation.get('token') ?? '' }
                  : {}),
              });
              location.replace('/');
            } catch (e) {
              setError((e as Error).message);
              setBusy(false);
            }
          }}
        >
          <label htmlFor="email">Email</label>
          <Input size="touch" id="email" name="email" type="email" autoComplete="username" required />
          <label htmlFor="password">Password{invited && ' · 12–100 characters'}</label>
          <Input
            size="touch"
            id="password"
            name="password"
            type="password"
            autoComplete={invited ? 'new-password' : 'current-password'}
            required
            minLength={12}
            maxLength={100}
          />
          {error && <p role="alert">{error}</p>}
          <Button type="submit" size="touch" isDisabled={busy}>
            {invited ? 'Accept and sign in' : 'Sign in'}
          </Button>
          {invited && <a href="/">Return to sign in</a>}
        </form>
      </section>
      <img src={artwork} alt="" />
    </main>
  );
}

function Host() {
  const [profile, setProfile] = useState<Profile>();
  const [access, setAccess] = useState<string>();
  const [dir, choose] = useState('');
  const [version, refresh] = useState(0);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  async function reload() {
    const next = await api<Profile>('profile');
    setProfile(next);
    setError('');
  }
  useEffect(() => {
    if (!invitation.has('invite'))
      void reload().catch(() => setError('Cannot open storage. Reload to reconnect.'));
  }, []);
  const user = profile?.user;
  const active = user?.folders.find((f) => f.dir === dir) ?? user?.folders[0];
  return (
    <UiI18nProvider>
      <header className="bar hosted">
        <div>
          <img src={wordmark} alt="Stow" />
          <span>Explorer</span>
        </div>
        {user && (
          <div>
            <span className="path">{user.email}</span>
            {user.admin && (
              <Button
                variant="outline"
                size="touch"
                onPress={() => {
                  setAccess(access === undefined ? '' : undefined);
                  setMessage('');
                }}
              >
                {access === undefined ? 'Manage access' : 'Files'}
              </Button>
            )}
            <Button
              variant="ghost"
              size="touch"
              onPress={async () => {
                try {
                  await api('logout');
                  location.replace('/');
                } catch {
                  setError('Sign out failed. Try again.');
                }
              }}
            >
              Sign out
            </Button>
          </div>
        )}
      </header>
      {error && <p role="alert">{error}</p>}
      {invitation.has('invite') || profile?.user === null ? (
        <Login />
      ) : !user || !profile ? null : user.admin && access !== undefined ? (
        <Access user={user} initial={access} editing={profile.editing} reload={reload} />
      ) : (
        <div className="layout">
          <aside className="rail">
            <nav aria-label="Shared folders">
              <h2 className="eyebrow">Folders</h2>
              {user.folders.map((f) => (
                <Button
                  size="touch"
                  variant="ghost"
                  key={f.dir}
                  aria-current={active?.dir === f.dir ? 'page' : undefined}
                  onPress={() => {
                    choose(f.dir);
                    setMessage('');
                  }}
                >
                  <FolderOpen />
                  <span>
                    {f.dir === '.' ? 'Workspace' : f.dir}
                    <small>{f.role}</small>
                  </span>
                </Button>
              ))}
            </nav>
          </aside>
          <main id="main">
            <div className="heading">
              <div>
                <p className="eyebrow">
                  Working files ·{' '}
                  {user.admin
                    ? 'Administrator'
                    : active?.role === 'editor' && profile.editing
                      ? 'Editor'
                      : 'Read only'}
                </p>
                <h1>{active?.dir === '.' ? 'Workspace' : (active?.dir ?? 'No folders shared')}</h1>
              </div>
              <Button
                size="icon-touch"
                aria-label="Refresh storage"
                variant="outline"
                onPress={() => location.reload()}
              >
                <RefreshCw />
              </Button>
            </div>
            {message && <p role="status">{message}</p>}
            {active ? (
              <Browser
                key={`${active.dir}-${version}`}
                shared={{
                  dir: active.dir,
                  workspace: profile.workspace!,
                  share: user.admin ? setAccess : undefined,
                  actions: (item) => (
                    <FileActions
                      item={item}
                      dir={active.dir}
                      editable={profile.editing && active.role === 'editor'}
                      refresh={() => {
                        refresh(version + 1);
                        setMessage(`Saved ${item.name} to working files.`);
                      }}
                    />
                  ),
                }}
              />
            ) : (
              <p>Ask the administrator for a new invitation.</p>
            )}
          </main>
        </div>
      )}
    </UiI18nProvider>
  );
}

createRoot(document.getElementById('root')!).render(<Host />);
