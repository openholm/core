import { useContext } from "react";
import { useHref, useLocation, useNavigate } from "react-router";
import { ShellContext } from "../shell/context";

// Opens a file of site in the library's detail drawer (?file=<pid>). In the library of that site it opens in place
// and the filters stay; anywhere else (the editor) it opens the library in a new tab, so the screen is not left.
export function useOpenInLibrary(site: number, pid: string): () => void {
  const navigate = useNavigate();
  const location = useLocation();
  const shell = useContext(ShellContext);
  const tab = useHref(`/media?site=${site}&file=${pid}`);
  return () => {
    if (pid === "") return;
    if (location.pathname === "/media" && shell?.site.id === site) {
      const search = new URLSearchParams(location.search);
      search.set("file", pid);
      void navigate({ pathname: "/media", search: search.toString() });
    } else {
      window.open(tab, "_blank", "noopener");
    }
  };
}
