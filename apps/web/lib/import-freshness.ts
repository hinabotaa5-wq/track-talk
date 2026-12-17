export type ImportInfo = { data_updated_at?: string | null; data_stale?: boolean };

// Keep metadata scoped to the exact list in the existing cache. A refresh replaces both together.
const info = new WeakMap<readonly unknown[], ImportInfo>();

export function rememberImport(rows: readonly unknown[], data: ImportInfo) {
  if (typeof data.data_stale === "boolean") {
    info.set(rows, { data_updated_at: data.data_updated_at, data_stale: data.data_stale });
  }
}

export function importInfo(rows: readonly unknown[]) {
  return info.get(rows);
}
