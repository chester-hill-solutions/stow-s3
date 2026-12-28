import { closeSync, constants, fstatSync, lstatSync, mkdtempSync, openSync, realpathSync, rmdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
function pin(path, pins) {
    const { O_RDONLY, O_DIRECTORY, O_NOFOLLOW } = constants;
    if (!O_DIRECTORY || !O_NOFOLLOW)
        throw new Error("cannot pin temporary directories on this platform");
    const original = lstatSync(path, { bigint: true });
    const fd = openSync(path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW);
    pins.push(fd);
    return () => {
        const pinned = fstatSync(fd, { bigint: true });
        const current = lstatSync(path, { bigint: true });
        for (const stat of [original, current]) {
            if (!stat.isDirectory() || !pinned.ino || stat.dev !== pinned.dev || stat.ino !== pinned.ino) {
                throw new Error(`directory identity changed: ${path}`);
            }
        }
    };
}
function closePins(pins, failures) {
    for (const fd of pins.reverse()) {
        try {
            closeSync(fd);
        }
        catch (error) {
            failures.push(error);
        }
    }
    pins.length = 0;
}
// Bind both names in the same turn as creation, before asynchronous startup.
// A caller-supplied path never enters this factory.
export function createSessionDirectory() {
    const requested = resolve(tmpdir());
    const parent = realpathSync(requested);
    const pins = [];
    let created;
    try {
        const verifyParent = pin(parent, pins);
        verifyParent();
        const path = mkdtempSync(join(parent, "stow-session-"));
        created = path;
        const verifyRoot = pin(path, pins);
        verifyParent();
        verifyRoot();
        const lifecycle = {};
        return {
            path,
            lifecycle,
            dispose(stopped, failures) {
                try {
                    const { child } = lifecycle;
                    if (!stopped || (child?.pid !== undefined && child.exitCode == null && child.signalCode == null)) {
                        throw new Error("server shutdown is unconfirmed");
                    }
                    if (realpathSync(requested) !== parent)
                        throw new Error("temporary parent changed");
                    verifyParent();
                    verifyRoot();
                    // Node lacks unlinkat. Keep identity checks adjacent to the single
                    // empty-directory removal; never enumerate or remove contents.
                    rmdirSync(path);
                }
                catch (cause) {
                    failures.push(new Error(`retained session directory: ${path}`, { cause }));
                }
                finally {
                    closePins(pins, failures);
                    lifecycle.child = undefined;
                }
            },
        };
    }
    catch (cause) {
        const failures = [cause];
        closePins(pins, failures);
        if (!created && failures.length === 1)
            throw cause;
        throw new AggregateError(failures, `cannot pin session directory; retained ${created ?? parent}`, { cause });
    }
}
//# sourceMappingURL=session-directory.js.map