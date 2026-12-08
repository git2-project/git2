import { useEffect, useState } from "react";
import { useApi, type ApiState } from "../../lib/useApi";

// useItems loads a list once and then keeps it in the page, so an added or
// deleted item shows at once without a reload. Items are newest first, as
// auth-svc lists them.
export function useItems<T extends { id: string }>(load: (signal: AbortSignal) => Promise<T[]>) {
  const state = useApi(load, []);
  const [items, setItems] = useState<T[] | null>(null);

  useEffect(() => {
    if (state.status === "ok") setItems(state.data);
  }, [state]);

  const view: ApiState<T[]> = items ? { status: "ok", data: items } : state;
  return {
    state: view,
    add: (item: T) => setItems((list) => [item, ...(list ?? [])]),
    remove: (id: string) => setItems((list) => (list ?? []).filter((x) => x.id !== id)),
  };
}
