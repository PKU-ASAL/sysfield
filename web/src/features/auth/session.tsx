import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useState,
  type ReactNode,
} from "react";
import { useResource } from "../../hooks/use-resource";
import { api, ApiError, setSessionCSRFToken } from "../../lib/api";

export interface Membership {
  campaign_id: string;
  campaign_name: string;
  team_id: string;
  team_name: string;
  state: string;
  waiting_for_pairing?: boolean;
}
export interface AuthSession {
  enabled: boolean;
  mode?: "oidc" | "local";
  auth_method?: "oidc" | "local" | "password";
  user: {
    id: string;
    student_id?: string;
    name: string;
    role: string;
    status?: "pending" | "approved" | "suspended";
  } | null;
  memberships?: Membership[];
  selected?: Membership | null;
  csrf_token?: string;
}
interface AuthContextValue extends AuthSession {
  loading: boolean;
  error?: Error;
  refresh: () => void;
  logout: () => Promise<void>;
}
const Context = createContext<AuthContextValue | null>(null);
export function AuthProvider({ children }: { children: ReactNode }) {
  const resource = useResource("browser-session", async () => {
    const data = await api.get<AuthSession>("/auth/session");
    if (data.user) {
      localStorage.removeItem("cyberfield_admin_token");
      localStorage.removeItem("cyberfield_contestant_token");
    }
    return data;
  });
  useLayoutEffect(() => {
    if (resource.data) setSessionCSRFToken(resource.data.csrf_token);
  }, [resource.data]);
  const [loggedOut, setLoggedOut] = useState(false);
  async function logout() {
    try {
      await api.post("/auth/logout");
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 401)) throw e;
      await api.post("/auth/team/logout");
    }
    setSessionCSRFToken(undefined);
    setLoggedOut(true);
    resource.refresh();
  }
  const refreshSession = resource.refresh;
  useEffect(() => {
    const refresh = () => refreshSession();
    window.addEventListener("cyberfield:session-expired", refresh);
    window.addEventListener("focus", refresh);
    return () => {
      window.removeEventListener("cyberfield:session-expired", refresh);
      window.removeEventListener("focus", refresh);
    };
  }, [refreshSession]);
  const data = resource.data ?? { enabled: false, user: null };
  return (
    <Context.Provider
      value={{
        ...data,
        user: loggedOut ? null : data.user,
        selected: loggedOut ? null : data.selected,
        loading: resource.data === undefined && resource.pending,
        error: resource.error,
        refresh: resource.refresh,
        logout,
      }}
    >
      {children}
    </Context.Provider>
  );
}
export function useAuthSession() {
  const auth = useContext(Context);
  if (!auth) throw new Error("AuthProvider missing");
  return auth;
}
