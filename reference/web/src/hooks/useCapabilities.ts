import { useEffect, useState } from "react";
import { BoardClient } from "../api/client";
import { problemFrom } from "../api/errors";
import type { Problem } from "../api/errors";
import type { Capabilities } from "../api/types";

type State = { capabilities?: Capabilities; error?: Problem; loading: boolean };

/** O quê: lê o discovery /.well-known/akanban uma vez. Onde: Board, ao iniciar. */
export function useCapabilities(client: BoardClient): State {
  const [state, setState] = useState<State>({ loading: true });
  useEffect(() => {
    let active = true;
    client.capabilities().then(
      ({ data }) => { if (active) setState({ capabilities: data, loading: false }); },
      (error: unknown) => { if (active) setState({ error: problemFrom(error), loading: false }); },
    );
    return () => { active = false; };
  }, [client]);
  return state;
}
