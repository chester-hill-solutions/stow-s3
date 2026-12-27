import { Database } from 'bun:sqlite';
import { drizzle } from 'drizzle-orm/bun-sqlite';
import {
  actorHasCapability,
  assertProductRoles,
  generateOpaqueToken,
  hashOpaqueToken,
  invitationalRolesFor,
  normalizeEmail,
  verifyOpaqueToken,
} from '@chester-hill-solutions/auth';
import {
  createInvitation,
  cancelInvitation,
  redeemInvitation,
} from '@chester-hill-solutions/auth-d1/invitation';
import { WORKSPACE_INVITATION_DDL } from '@chester-hill-solutions/auth-d1/invitation-sql';
import { WORKSPACE_MEMBER_DDL } from '@chester-hill-solutions/auth-d1/workspace-member-sql';
import { BootstrapPasswordSchema, EmailSchema } from '@chester-hill-solutions/validation/schemas/common';

const roles = [
  { id: 'admin', rank: 3, invites: ['reader', 'editor'] },
  { id: 'editor', rank: 2, invites: [] },
  { id: 'reader', rank: 1, invites: [] },
];
assertProductRoles(roles);
const permissions = new Map([
  ['reader', ['read']],
  ['editor', ['read', 'save']],
  ['admin', ['manage', 'read']],
]);
export class Denied extends Error {}
export const requireAccess = (ok, message = 'Access unavailable. Refresh or contact the administrator.') => {
  if (!ok) throw new Denied(message);
};

function address(raw) {
  const parsed = EmailSchema.safeParse(raw);
  requireAccess(parsed.success && raw.length <= 254, 'Enter a valid email address.');
  return normalizeEmail(parsed.data);
}

function password(value) {
  requireAccess(BootstrapPasswordSchema.safeParse(value).success, 'Use a password of 12–100 characters.');
  return value;
}

function can(user, directory, role, action) {
  return actorHasCapability(
    {
      type: 'session',
      userId: user.id,
      workspaceId: directory,
      capabilities: new Set(permissions.get(role) ?? []),
    },
    action,
  );
}

// One native workspace per host. A CHS membership is scoped to a single directory.
export async function accounts(file, binding, init) {
  const email = init && address(init.email);
  const hash = init && (await Bun.password.hash(password(init.password), 'argon2id'));
  const sql = new Database(file, { create: !!init, readwrite: true, strict: true });
  sql.exec('PRAGMA foreign_keys=ON; PRAGMA busy_timeout=3000;');
  if (init) {
    sql.transaction(() => {
      sql.exec(`
        CREATE TABLE binding (identity TEXT PRIMARY KEY);
        CREATE TABLE account (id TEXT PRIMARY KEY, email TEXT UNIQUE NOT NULL, hash TEXT NOT NULL, admin INTEGER NOT NULL DEFAULT 0);
        CREATE TABLE session (digest TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES account(id), expires INTEGER NOT NULL);
        CREATE TABLE workspace (id TEXT PRIMARY KEY);
        ${WORKSPACE_MEMBER_DDL}
        CREATE UNIQUE INDEX principal ON workspace_member(workspace_id,user_id);
        ${WORKSPACE_INVITATION_DDL}
      `);
      sql.query('INSERT INTO binding VALUES (?)').run(binding);
      sql.query('INSERT INTO account VALUES (?,?,?,1)').run(crypto.randomUUID(), email, hash);
    })();
    sql.close();
    return;
  }
  requireAccess(
    sql.query('SELECT identity FROM binding').get()?.identity === binding,
    'Access database belongs to a different origin, registry or workspace.',
  );
  const db = drizzle(sql);
  const dummy = await Bun.password.hash(generateOpaqueToken(), 'argon2id');
  const identity = (digest) =>
    sql
      .query(
        `SELECT id,email,admin FROM account JOIN session
    ON account.id=session.user_id WHERE digest=? AND expires>?`,
      )
      .get(digest, Date.now());
  const membership = (user, dir) =>
    sql.query('SELECT role_id FROM workspace_member WHERE user_id=? AND workspace_id=?').get(user.id, dir)
      ?.role_id;
  const manager = (user) => can(user, '.', user.admin ? 'admin' : '', 'manage');
  const allowed = (user, dir, action) =>
    can(user, dir, manager(user) ? 'admin' : membership(user, dir), action);

  async function login(input) {
    const email = address(input.email);
    const secret = password(input.password);
    const existing = sql.query('SELECT * FROM account WHERE email=?').get(email);
    const valid = await Bun.password.verify(secret, existing?.hash ?? dummy);
    const userId = existing?.id ?? crypto.randomUUID();
    if (input.invite) {
      const inv = sql
        .query(
          `SELECT * FROM workspace_invitation
        WHERE id=? AND email=? AND status='pending' AND expires_at>?`,
        )
        .get(input.invite, email, Date.now());
      requireAccess(
        inv &&
          (!existing || valid) &&
          typeof input.token === 'string' &&
          verifyOpaqueToken(input.token, inv.token_hash),
        'Check your invitation, email and password. Ask the administrator for a new link if needed.',
      );
      // Deliver the one-time credential privately to the named recipient.
      // An existing account additionally has to prove its current password.
      if (!existing) {
        sql
          .query('INSERT INTO account(id,email,hash) VALUES (?,?,?)')
          .run(userId, email, await Bun.password.hash(secret, 'argon2id'));
      }
      await redeemInvitation(
        db,
        {
          invitationId: inv.id,
          rawToken: input.token,
          verifiedEmail: email,
          userId,
        },
        { roles },
      );
    } else requireAccess(existing && valid, 'Check your email and password.');
    const key = generateOpaqueToken();
    sql.query('DELETE FROM session WHERE expires<=?').run(Date.now());
    sql
      .query('INSERT INTO session VALUES (?,?,?)')
      .run(hashOpaqueToken(key), userId, Date.now() + 8 * 3600000);
    return key;
  }

  function profile(user) {
    if (!user) return null;
    const admin = manager(user);
    const folders = sql
      .query(
        `SELECT workspace_id AS dir,role_id AS role FROM workspace_member
      WHERE user_id=? AND role_id IN ('reader','editor') ORDER BY dir`,
      )
      .all(user.id);
    if (!admin) return { email: user.email, folders };
    const members = sql
      .query(
        `SELECT m.id,a.email,m.workspace_id AS dir,m.role_id AS role
      FROM workspace_member m JOIN account a ON a.id=m.user_id WHERE a.admin=0 ORDER BY dir,email`,
      )
      .all();
    const pending = sql
      .query(
        `SELECT id,email,workspace_id AS dir,role_id AS role,expires_at AS expires
      FROM workspace_invitation WHERE status='pending' AND expires_at>? ORDER BY expires_at`,
      )
      .all(Date.now());
    return { admin, email: user.email, folders: [{ dir: '.', role: 'admin' }], members, pending };
  }

  async function manage(user, input) {
    requireAccess(manager(user));
    const { op, dir, role, id } = input;
    if (op === 'cancel') {
      await cancelInvitation(db, id, dir);
    } else if (op === 'revoke') {
      const member = sql
        .query("DELETE FROM workspace_member WHERE id=? AND role_id!='admin' RETURNING user_id")
        .get(id);
      requireAccess(member);
      sql.query('DELETE FROM session WHERE user_id=?').run(member.user_id);
    } else {
      requireAccess(invitationalRolesFor('admin', roles).includes(role));
      if (op === 'role') {
        requireAccess(
          sql.query("UPDATE workspace_member SET role_id=? WHERE id=? AND role_id!='admin'").run(role, id)
            .changes === 1,
        );
      } else {
        requireAccess(op === 'invite');
        const email = address(input.email);
        requireAccess(email !== user.email, 'The administrator already has access.');
        const existing = sql.query('SELECT id FROM account WHERE email=?').get(email);
        requireAccess(!existing || !membership(existing, dir), 'Change the existing role below.');
        sql.query('INSERT OR IGNORE INTO workspace VALUES (?)').run(dir);
        sql
          .query(
            "INSERT OR IGNORE INTO workspace_member(id,workspace_id,user_id,role_id) VALUES (?,?,?,'admin')",
          )
          .run(crypto.randomUUID(), dir, user.id);
        const { invitation, rawToken } = await createInvitation(
          db,
          {
            id: crypto.randomUUID(),
            workspaceId: dir,
            email,
            roleId: role,
            invitedByUserId: user.id,
            expiresAt: new Date(Date.now() + 86400000),
          },
          { roles },
        );
        return { invite: invitation.id, token: rawToken, email };
      }
    }
    return {};
  }

  // Serialize local transactions, including CHS's asynchronous multi-statement invitation flows.
  // Readers never observe partially accepted grants.
  async function transaction(fn) {
    sql.exec('BEGIN IMMEDIATE');
    try {
      const result = await fn();
      sql.exec('COMMIT');
      return result;
    } catch (error) {
      sql.exec('ROLLBACK');
      throw error;
    }
  }
  return {
    transaction,
    login,
    identity,
    profile,
    allowed,
    manager,
    manage,
    logout: (digest) => sql.query('DELETE FROM session WHERE digest=?').run(digest),
  };
}
