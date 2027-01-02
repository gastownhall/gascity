// Short-lived, principal-bound continuation state (result pages, upstream
// cursors, transcript snapshots). In memory only: a restart forgets it and the
// caller is told to start a fresh read.
import crypto from "node:crypto";

/** A cached value: whose it is, when it expires, and roughly how big it is. */
export interface Owned {
  readonly owner: string;
  readonly expires: number;
  readonly bytes?: number;
}

/** Bounds for one cache. */
export interface CacheLimits {
  maxEntries: number;
  maxBytes?: number;
}

/** Five minutes: long enough to page through a result, short enough to forget. */
export const CURSOR_TTL_MS = 300_000;

/**
 * Expiring, size-bounded map whose entries are visible only to their owner.
 * Keys are random UUIDs; the oldest entry is evicted first.
 */
export class TtlCache<V extends Owned> {
  private readonly m = new Map<string, V>();

  constructor(
    private readonly limits: CacheLimits,
    private readonly now: () => number,
  ) {}

  /** Store a value and return its fresh key. */
  put(value: V): string {
    this.prune();
    const key = crypto.randomUUID();
    this.m.set(key, value);
    while (this.m.size > this.limits.maxEntries || this.overBytes()) {
      const oldest = this.m.keys().next().value;
      if (oldest === undefined || oldest === key) break;
      this.m.delete(oldest);
    }
    return key;
  }

  /** The owner's live value under key, or undefined. */
  get(key: string, owner: string): V | undefined {
    this.prune();
    const v = this.m.get(key);
    return v && v.owner === owner ? v : undefined;
  }

  /** The owner's first live value matching pred, with its key. */
  find(owner: string, pred: (v: V) => boolean): [string, V] | undefined {
    this.prune();
    for (const entry of this.m) if (entry[1].owner === owner && pred(entry[1])) return entry;
    return undefined;
  }

  /** True while key is stored and unexpired. */
  has(key: string): boolean {
    this.prune();
    return this.m.has(key);
  }

  private prune(): void {
    const t = this.now();
    for (const [k, v] of this.m) if (v.expires <= t) this.m.delete(k);
  }

  private overBytes(): boolean {
    if (this.limits.maxBytes === undefined) return false;
    let total = 0;
    for (const v of this.m.values()) total += v.bytes ?? 0;
    return total > this.limits.maxBytes;
  }
}

/**
 * One cache per (scope object, name): every server built from the same
 * dependencies shares it, and separate servers never do.
 */
export function scopedCache<V extends Owned>(
  scope: object,
  name: string,
  limits: CacheLimits,
  now: () => number,
): TtlCache<V> {
  let byName = registry.get(scope);
  if (!byName) {
    byName = new Map();
    registry.set(scope, byName);
  }
  let cache = byName.get(name);
  if (!cache) {
    cache = new TtlCache<Owned>(limits, now);
    byName.set(name, cache);
  }
  return cache as TtlCache<V>;
}

const registry = new WeakMap<object, Map<string, TtlCache<Owned>>>();
