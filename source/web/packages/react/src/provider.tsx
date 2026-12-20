import type { DataSource } from "@lydite/sdk";
import { createContext, type ReactNode, useMemo } from "react";

export interface Scope {
  source: DataSource;
  branch: string;
}

// Context is null outside a LyditeProvider, which the hooks refuse rather than
// read from a source nobody supplied.
export const Context = createContext<Scope | null>(null);

export interface LyditeProviderProps extends Scope {
  children?: ReactNode;
}

// LyditeProvider holds the DataSource every hook below it reads through, and
// branch, the base branch a run is compared against.
export function LyditeProvider({ source, branch, children }: LyditeProviderProps) {
  const scope = useMemo(() => ({ source, branch }), [source, branch]);
  return <Context.Provider value={scope}>{children}</Context.Provider>;
}
