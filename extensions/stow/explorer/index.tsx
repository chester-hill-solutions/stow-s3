import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import {
  Archive,
  ArrowLeftRight,
  Box,
  FolderOpen,
  History as HistoryIcon,
  LockKeyhole,
  RefreshCw,
} from 'lucide-react';
import { getStringParam } from '@chester-hill-solutions/search-params';
import { Button } from '../src/workspace/ui/button';
import { UiI18nProvider } from '../src/workspace/ui/i18n';
import { date, remember, useRead, type Catalog, type History, type Workspace } from './data';
import { CopyReference } from './review';
import { Browser, Compare } from './views';
import wordmark from '../../../site/assets/wordmark.svg';
import artwork from '../../../site/assets/storage-hero.svg';

function name(ws: Workspace) {
  return ws.dir.split('/').filter(Boolean).pop() || ws.id;
}

function Storage({ catalog }: { catalog: Catalog }) {
  const [active, setActive] = useState(getStringParam(new URLSearchParams(location.search), 'workspace'));
  const [saved, setSaved] = useState('');
  const [compare, setCompare] = useState(false);
  const ws = catalog.results.find((row) => row.id === active) ?? catalog.results.at(-1);
  const { data, error } = useRead<History>(ws ? { op: 'history', workspace: ws.id } : null);
  const checkpoints = data?.items.slice().sort((a, b) => Date.parse(b.created) - Date.parse(a.created)) ?? [];
  const checkpoint = checkpoints.find((item) => item.id === saved);
  const title = ws ? name(ws) : catalog.bucket;
  function open(id = '') {
    setSaved(id);
    setCompare(false);
  }
  if (!title)
    return (
      <main id="main" className="empty">
        <section>
          <p className="eyebrow">Local registry</p>
          <h1>No workspaces yet.</h1>
          <p>Prepare a workspace from a manifest, then refresh Explorer.</p>
          <pre>stow-s3 workspace prepare --manifest task.json</pre>
          <p>
            Looking for an existing workspace? Start Explorer with <code>--registry-dir</code> and the path to
            its registry.
          </p>
          <p className="path">{catalog.registry_dir}</p>
        </section>
        <img src={artwork} alt="" />
      </main>
    );
  return (
    <div className="layout">
      <aside className="rail">
        <nav aria-label="Storage">
          <h2 className="eyebrow">{ws ? 'Workspaces' : 'Bucket'}</h2>
          {catalog.bucket && (
            <div className="current">
              <Box />
              {catalog.bucket}
            </div>
          )}
          {catalog.results
            .slice()
            .reverse()
            .map((row) => (
              <Button
                key={row.id}
                variant="ghost"
                size="touch"
                title={row.dir}
                aria-current={row.id === ws?.id && !saved && !compare ? 'page' : undefined}
                onPress={() => {
                  setActive(row.id);
                  remember(row.id);
                  open();
                }}
              >
                <FolderOpen />
                <span>
                  {name(row)}
                  <small>{row.id}</small>
                  {!row.readable ? (
                    <small>Directory unavailable</small>
                  ) : (
                    row.has_ttl && row.expires_in_seconds <= 0 && <small>TTL elapsed</small>
                  )}
                </span>
              </Button>
            ))}
        </nav>
        {ws && (
          <nav aria-label="Saved views">
            <h2 className="eyebrow">
              Checkpoints{' '}
              {data && (
                <span>
                  {checkpoints.length}
                  {data.partial && '+'}
                </span>
              )}
            </h2>
            {error && <p role="alert">{error}</p>}
            {!data && !error && <p role="status">Loading history…</p>}
            {data?.partial && (
              <p>
                Partial history. The registry scan stops at 1,000 manifests and skips unreadable ones. Check
                the registry before cleanup.
              </p>
            )}
            {data && !checkpoints.length && !data.partial && <p>Saved checkpoints will appear here.</p>}
            {checkpoints.length >= 2 && (
              <Button
                size="touch"
                variant="outline"
                aria-current={compare ? 'page' : undefined}
                onPress={() => setCompare(true)}
              >
                <ArrowLeftRight />
                Compare
              </Button>
            )}
            <div className="timeline">
              {checkpoints.map((cp) => (
                <Button
                  key={cp.id}
                  size="touch"
                  variant="ghost"
                  title={cp.id}
                  aria-current={!compare && cp.id === saved ? 'page' : undefined}
                  onPress={() => open(cp.id)}
                >
                  <HistoryIcon />
                  <span>
                    {date(cp.created)}
                    <small>
                      {cp.id.slice(0, 11)} · {cp.files} files
                    </small>
                  </span>
                </Button>
              ))}
            </div>
          </nav>
        )}
        <div className="location">
          <Archive />
          <span>{catalog.registry_dir ?? 'Local object store'}</span>
        </div>
      </aside>
      <main id="main" key={ws?.id} tabIndex={-1}>
        <div className="heading">
          <div>
            <p className="eyebrow">
              {compare
                ? 'Checkpoint comparison'
                : checkpoint
                  ? 'Saved checkpoint'
                  : ws
                    ? 'Working files'
                    : 'Local bucket'}
            </p>
            <h1>{title}</h1>
          </div>
          {(compare || checkpoint) && (
            <Button size="touch" variant="outline" onPress={() => open()}>
              <FolderOpen />
              Working files
            </Button>
          )}
        </div>
        {checkpoint && !compare && (
          <div className="saved-id">
            <code>{checkpoint.id}</code>
            <CopyReference key={checkpoint.id} uri={checkpoint.id} label="Copy checkpoint ID" />
            <p>
              Restore makes a separate copy in a fresh directory. To compare current text, select a saved
              file.
            </p>
          </div>
        )}
        {ws && !ws.readable && !checkpoint && !compare && (
          <p role="alert">
            Working directory unavailable. Check the path before pruning. Saved checkpoints may still be
            readable.
          </p>
        )}
        {compare && ws ? (
          <Compare workspace={ws.id} checkpoints={checkpoints} selected={saved} />
        ) : (
          <Browser
            key={saved}
            ws={ws}
            bucket={catalog.bucket}
            checkpoint={checkpoint}
            count={data?.partial ? undefined : data?.items.length}
          />
        )}
      </main>
    </div>
  );
}

function Connection() {
  const { data, error } = useRead<Catalog>({ op: 'catalog' });
  if (data) return <Storage catalog={data} />;
  return (
    <main id="main" className="empty">
      <section>
        <p className="eyebrow">Stow Explorer</p>
        {error ? (
          <>
            <h1>Connection unavailable</h1>
            <p role="alert">{error}</p>
          </>
        ) : (
          <h1 role="status">Opening storage…</h1>
        )}
      </section>
      <img src={artwork} alt="" />
    </main>
  );
}

function App() {
  const [version, refresh] = useState(0);
  return (
    <UiI18nProvider>
      <header className="bar">
        <div>
          <img src={wordmark} alt="Stow" />
          <span>Explorer</span>
        </div>
        <div>
          <span className="status">
            <LockKeyhole />
            Local · Read-only
          </span>
          <Button
            size="icon-touch"
            aria-label="Refresh storage"
            variant="outline"
            title="Refresh storage"
            onPress={() => refresh(version + 1)}
          >
            <RefreshCw />
          </Button>
        </div>
      </header>
      <Connection key={version} />
    </UiI18nProvider>
  );
}

createRoot(document.getElementById('root')!).render(<App />);
