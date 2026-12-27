import { useCallback, useRef, useState } from 'react';
import {
  ArrowDown,
  ArrowUp,
  Box,
  ChevronLeft,
  ChevronRight,
  File,
  FileCode,
  FileText,
  Folder,
  Search,
  X,
} from 'lucide-react';
import {
  applySortOrder,
  getNextSingleSortState,
  getAriaSortValue,
  type SortOrder,
} from '@chester-hill-solutions/sort';
import { Button } from '../src/workspace/ui/button';
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
} from '../src/workspace/ui/breadcrumb';
import { Input } from './ui/input';
import { NativeSelect } from './ui/native-select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table';
import {
  date,
  fileUri,
  size,
  useRead,
  useListing,
  type Changes,
  type Workspace,
  type Checkpoint,
  type Entry,
  type Scope,
} from './data';
import artwork from '../../../site/assets/storage-hero.svg';

import { Cleanup, CopyReference, Preview } from './review';

function Pager({
  pages,
  next,
  change,
}: {
  pages: string[];
  next?: string;
  change: (next: string[]) => void;
}) {
  if (!pages.length && !next) return null;
  return (
    <div className="pager">
      <Button
        size="icon-touch"
        variant="outline"
        aria-label="Previous page"
        isDisabled={!pages.length}
        onPress={() => change(pages.slice(0, -1))}
      >
        <ChevronLeft />
      </Button>
      Page {pages.length + 1}
      <Button
        size="icon-touch"
        variant="outline"
        aria-label="Next page"
        isDisabled={!next}
        onPress={() => next && change([...pages, next])}
      >
        <ChevronRight />
      </Button>
    </div>
  );
}

function Icon({ item }: { item: Entry }) {
  if (item.kind === 'directory') return <Folder className="folder" />;
  if (/\.(tsx?|jsx?|json|css|go|blood|py|html)$/i.test(item.name)) return <FileCode />;
  if (/\.(md|txt|csv)$/i.test(item.name)) return <FileText />;
  return <File />;
}

export function Browser({
  shared,
  ws,
  bucket,
  checkpoint,
  count,
}: {
  shared?: {
    dir: string;
    workspace: string;
    share?: (path: string) => void;
    actions: (entry: Entry) => React.ReactNode;
  };
  ws?: Workspace;
  bucket?: string;
  checkpoint?: Checkpoint;
  count?: number;
}) {
  const [folders, setFolders] = useState<Entry[]>([]);
  const [pages, setPages] = useState<string[]>([]);
  const [selected, select] = useState<Entry>();
  const focusPreview = useCallback((node: HTMLDivElement | null) => {
    if (node && matchMedia('(max-width:66rem)').matches) node.focus();
  }, []);
  const trigger = useRef<HTMLElement | null>(null);
  function show(item: Entry) {
    trigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    select(item);
  }
  const [filter, setFilter] = useState('');
  const [prefix, setPrefix] = useState('');
  const [sort, setSort] = useState<{ sortBy: string; sortOrder: SortOrder }>({
    sortBy: 'name',
    sortOrder: 'asc',
  });
  const scope = { workspace: ws?.id ?? shared?.workspace, checkpoint: checkpoint?.id, dir: shared?.dir };
  const { data, error } = useListing(scope, pages.at(-1) ?? '', prefix, folders.at(-1)?.uri ?? '');
  const items =
    data?.items.filter((e) => bucket || e.name.toLocaleLowerCase().includes(filter.toLocaleLowerCase())) ??
    [];
  items.sort(
    (a, b) =>
      Number(b.kind === 'directory') - Number(a.kind === 'directory') ||
      applySortOrder(
        sort.sortBy === 'size' ? a.size - b.size : a.name.localeCompare(b.name, undefined, { numeric: true }),
        sort.sortOrder,
      ),
  );
  function navigate(path: Entry[], next: string[] = []) {
    setFolders(path);
    setPages(next);
    select(undefined);
    if (!bucket) setFilter('');
  }
  function sortHeading(column: string, label: string) {
    return (
      <TableHead scope="col" aria-sort={getAriaSortValue(sort.sortBy, sort.sortOrder, column)}>
        <Button
          size="touch"
          variant="ghost"
          onPress={() =>
            setSort(
              getNextSingleSortState({
                columnKey: column,
                currentSortBy: sort.sortBy,
                currentSortOrder: sort.sortOrder,
                defaultSortOrder: 'asc',
              }),
            )
          }
        >
          {label}
          {sort.sortBy === column && (sort.sortOrder === 'asc' ? <ArrowUp /> : <ArrowDown />)}
        </Button>
      </TableHead>
    );
  }
  return (
    <div className="panes">
      <section aria-label="Contents">
        <div className="tools">
          <Breadcrumb aria-label="Path">
            <BreadcrumbList>
              {['Root', ...folders.map((item) => item.name)].map((label, i) => (
                <BreadcrumbItem key={i}>
                  {i === folders.length ? (
                    <BreadcrumbPage>{label}</BreadcrumbPage>
                  ) : (
                    <BreadcrumbLink onPress={() => navigate(folders.slice(0, i))}>{label}</BreadcrumbLink>
                  )}
                </BreadcrumbItem>
              ))}
            </BreadcrumbList>
          </Breadcrumb>
          {shared?.share && folders.length > 0 && (
            <Button size="touch" variant="outline" onPress={() => shared.share?.(folders.at(-1)!.path)}>
              Share folder
            </Button>
          )}
          <form
            role="search"
            onSubmit={(e) => {
              e.preventDefault();
              if (bucket) {
                setPrefix(filter);
                navigate([]);
              }
            }}
          >
            <Search />
            <Input
              type="search"
              aria-label={bucket ? 'Object prefix' : 'Filter this page'}
              size="touch"
              placeholder={bucket ? 'Object prefix' : 'Filter this page'}
              value={filter}
              onChange={(e) => {
                setFilter(e.target.value);
                select(undefined);
              }}
            />
            {bucket && (
              <Button type="submit" size="touch">
                Find
              </Button>
            )}
          </form>
        </div>
        {!bucket && (data?.next || pages.length > 0) && (
          <p className="notice">
            Filtering and sorting apply to this page. Check other pages for more matches.
          </p>
        )}
        {prefix && <p className="path">Prefix: {prefix}</p>}
        {error ? (
          <p role="alert">{error}</p>
        ) : !data ? (
          <p role="status">Loading contents…</p>
        ) : (
          <>
            <Table aria-label={bucket ? 'Objects' : 'Files and folders'}>
              <TableHeader>
                <TableRow>
                  {sortHeading('name', 'Name')}
                  {sortHeading('size', 'Size')}
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((item) => (
                  <TableRow key={item.uri} data-selected={item.uri === selected?.uri || undefined}>
                    <TableCell>
                      <Button
                        variant="ghost"
                        size="touch"
                        title={item.name}
                        aria-pressed={item.kind === 'file' ? selected?.uri === item.uri : undefined}
                        onPress={() =>
                          item.kind === 'directory' ? navigate([...folders, item]) : show(item)
                        }
                      >
                        <Icon item={item} />
                        <span>{item.name}</span>
                      </Button>
                    </TableCell>
                    <TableCell>{item.kind === 'directory' ? <ChevronRight /> : size(item.size)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            <div className="bottom">
              <span role="status">
                {items.length
                  ? `${items.length} ${items.length === 1 ? 'item' : 'items'}${data.next || pages.length ? ' on this page' : ''}`
                  : filter || prefix
                    ? bucket
                      ? 'No matches'
                      : 'No matches on this page'
                    : bucket
                      ? 'This bucket is empty.'
                      : 'This folder is empty.'}
              </span>
              <Pager pages={pages} next={data.next} change={(p) => navigate(folders, p)} />
            </div>
            {data.more && (
              <p>Partial listing. Refresh or check the directory directly before drawing conclusions.</p>
            )}
          </>
        )}
      </section>
      <aside className="inspector" aria-label="Inspector">
        <div className="inspector-title">
          <h2 className="eyebrow">{selected ? 'Preview' : 'Inspector'}</h2>
          {selected && (
            <Button
              size="icon-touch"
              variant="ghost"
              aria-label="Close preview"
              onPress={() => {
                select(undefined);
                trigger.current?.focus();
              }}
            >
              <X />
            </Button>
          )}
        </div>
        {selected ? (
          <div key={selected.uri} className="preview" tabIndex={-1} ref={focusPreview}>
            <h3>{selected.name}</h3>
            <p className="path">
              {selected.mimeType ?? selected.path} · {size(selected.size)}
            </p>
            <p>
              {checkpoint
                ? 'Saved file · Immutable while retained.'
                : bucket
                  ? 'Live object · May change.'
                  : 'Working file · May change.'}
            </p>
            <Preview scope={scope} uri={selected.uri} bytes={selected.size} item={selected} />
            {!shared && (
              <p className="notice">
                {checkpoint
                  ? 'The reference opens this saved version in a host with the same checkpoint selected.'
                  : 'The reference follows current contents in a compatible host.'}{' '}
                It grants no access.
              </p>
            )}
            {shared ? shared.actions(selected) : <CopyReference uri={selected.uri} />}
          </div>
        ) : shared ? (
          <>
            <img className="art" src={artwork} alt="" />
            <h3>Working files</h3>
            <p>Choose a file to preview or download its current contents. Files can change between visits.</p>
          </>
        ) : (
          <>
            <img className="art" src={artwork} alt="" />
            <h3>{checkpoint ? 'Saved files' : bucket ? 'Bucket details' : 'Workspace details'}</h3>
            <dl>
              {ws && (
                <>
                  <dt>Workspace ID</dt>
                  <dd className="path">{ws.id}</dd>
                </>
              )}
              {checkpoint ? (
                <>
                  <dt>Checkpoint</dt>
                  <dd className="path">{checkpoint.id}</dd>
                  <dt>Created</dt>
                  <dd>{date(checkpoint.created)}</dd>
                  <dt>Captured</dt>
                  <dd>
                    {checkpoint.files} files · {checkpoint.objects} objects · {size(checkpoint.bytes)}
                  </dd>
                </>
              ) : (
                <>
                  <dt>{ws ? 'Primary bucket' : 'Bucket'}</dt>
                  <dd>
                    <Box />
                    {bucket ?? ws?.bucket}
                  </dd>
                  {ws && (
                    <>
                      <dt>Last used</dt>
                      <dd>{date(ws.last_used)}</dd>
                      <dt>Directory</dt>
                      <dd className="path">{ws.dir}</dd>
                    </>
                  )}
                  {count !== undefined && (
                    <>
                      <dt>Checkpoints</dt>
                      <dd>{count}</dd>
                    </>
                  )}
                </>
              )}
            </dl>
            {ws && !checkpoint && <Cleanup ws={ws} count={count} />}
            {ws && !checkpoint && (
              <p className="notice">
                Resume opens these working files, including edits after the last checkpoint.
              </p>
            )}
          </>
        )}
      </aside>
    </div>
  );
}

export function Compare({
  workspace,
  checkpoints,
  selected,
}: {
  workspace: string;
  checkpoints: Checkpoint[];
  selected: string;
}) {
  const position = Math.max(
    0,
    checkpoints.findIndex((cp) => cp.id === selected),
  );
  const targetIndex = Math.min(position, checkpoints.length - 2);
  const target = checkpoints[targetIndex];
  const [to, setTo] = useState(target.id);
  const [from, setFrom] = useState(
    (checkpoints.find((cp) => cp.id === target.parent_id) ?? checkpoints[targetIndex + 1]).id,
  );
  const [pages, setPages] = useState<string[]>([]);
  const [index, select] = useState(0);
  const { data, error } = useRead<Changes>(
    from === to ? null : { op: 'diff', workspace, from_id: from, to_id: to, cursor: pages.at(-1) },
  );
  const changes = data?.entries.map((row) => row.change ?? row.object_change ?? row.bucket_change) ?? [];
  const item = changes[index];
  function page(stack: string[]) {
    setPages(stack);
    select(0);
  }
  return (
    <section className="compare">
      <p>Compare two saved checkpoints. Later working edits are excluded.</p>
      <div className="pair">
        {['From', 'To'].map((label) => (
          <label key={label}>
            {label}
            <NativeSelect
              size="touch"
              value={label === 'From' ? from : to}
              onChange={(e) => {
                (label === 'From' ? setFrom : setTo)(e.target.value);
                page([]);
              }}
            >
              {checkpoints.map((cp) => (
                <option value={cp.id} key={cp.id}>
                  {date(cp.created)} · {cp.id.slice(0, 11)}
                </option>
              ))}
            </NativeSelect>
          </label>
        ))}
      </div>
      {from === to ? (
        <p>Choose two different checkpoints.</p>
      ) : error ? (
        <p role="alert">{error}</p>
      ) : !data ? (
        <p role="status">Comparing checkpoints…</p>
      ) : !changes.length ? (
        <p>No changes between these checkpoints.</p>
      ) : (
        <>
          <h2 className="eyebrow">Changes</h2>
          {changes.map((change, i) => (
            <Button key={i} size="touch" variant="ghost" aria-pressed={i === index} onPress={() => select(i)}>
              <span>{change.path ?? [change.bucket, change.key].filter(Boolean).join('/')}</span>
              <code>{change.kind}</code>
            </Button>
          ))}
          <Pager pages={pages} next={data.next_cursor} change={page} />
          {item && (
            <div className="pair">
              {(
                [
                  ['Before', from, item.from],
                  ['After', to, item.to],
                ] as const
              ).map(([label, id, side]) => (
                <section key={label}>
                  <h3>{label}</h3>
                  {!side ? (
                    <p>
                      {(label === 'Before' ? item.kind === 'added' : item.kind === 'deleted')
                        ? 'Absent'
                        : 'Bucket present'}
                    </p>
                  ) : (
                    <>
                      <p className="path">
                        {size(side.size)} · {side.content_type ?? side.mode?.toString(8)}
                        <br />
                        SHA-256 {side.sha256}
                      </p>
                      {item.path ? (
                        <Preview
                          scope={{ workspace, checkpoint: id }}
                          uri={fileUri(workspace, id, item.path)}
                          bytes={side.size}
                        />
                      ) : (
                        <pre>{JSON.stringify(side, null, 2)}</pre>
                      )}
                    </>
                  )}
                </section>
              ))}
            </div>
          )}
        </>
      )}
    </section>
  );
}
