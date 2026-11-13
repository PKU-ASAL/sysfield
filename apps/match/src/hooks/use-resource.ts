import { useCallback, useEffect, useRef, useState } from "react";

/** A resource belongs to one URL/identity. Late responses never cross that boundary. */
export function useResource<T>(
  key: string,
  load: () => Promise<T>,
  interval = 0,
) {
  const loader = useRef(load);
  loader.current = load;
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{
    key: string;
    data?: T;
    error?: Error;
    updated?: number;
    pending: boolean;
    refreshing: boolean;
  }>({ key, pending: true, refreshing: true });
  useEffect(() => {
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      setState((s) =>
        s.key === key
          ? { ...s, pending: s.data === undefined, refreshing: true }
          : { key, pending: true, refreshing: true },
      );
      try {
        const data = await loader.current();
        if (!disposed)
          setState({
            key,
            data,
            updated: Date.now(),
            pending: false,
            refreshing: false,
          });
      } catch (error) {
        if (!disposed)
          setState((s) => ({
            ...(s.key === key ? s : { key }),
            error: error instanceof Error ? error : new Error(String(error)),
            pending: false,
            refreshing: false,
          }));
      } finally {
        if (!disposed && interval) timer = setTimeout(read, interval);
      }
    }
    read();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [key, revision, interval]);
  const refresh = useCallback(() => setRevision((n) => n + 1), []);
  return {
    ...(state.key === key
      ? state
      : {
          pending: true,
          refreshing: true,
          data: undefined,
          error: undefined,
          updated: undefined,
        }),
    refresh,
  };
}
