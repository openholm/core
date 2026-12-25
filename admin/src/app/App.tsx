import { lazy, Suspense } from "react";
import { Route, Routes } from "react-router";
import { Invite } from "../auth/Invite";
import { Reset } from "../auth/Reset";
import { SignIn } from "../auth/SignIn";
import { EntryEditor } from "../content/EntryEditor";
import { EntryList } from "../content/EntryList";
import { ExtensionScreen } from "../ext/ExtensionScreen";
import { SideBySide } from "../content/translate/SideBySide";
import { FormEditor } from "../forms-builder/FormEditor";
import { FormsList } from "../forms-builder/FormsList";
import { History } from "../history/History";
import { Inbox } from "../inbox/Inbox";
import { Jobs } from "../jobs/Jobs";
import { Account } from "../account/Account";
import { Library } from "../media/Library";
import { Trash } from "../media/Trash";
import { Menus } from "../menus/Menus";
import { NotFound } from "../shell/Placeholders";
import { Scheduled } from "../scheduled/Scheduled";
import { Domain } from "../settings/Domain";
import { Gated } from "../settings/Gated";
import { Languages } from "../settings/Languages";
import { Modules } from "../settings/Modules";
import { People } from "../settings/People";
import { Redirects } from "../settings/Redirects";
import { Roles } from "../settings/Roles";
import { SiteSettings } from "../settings/SiteSettings";
import { Texts } from "../settings/Texts";
import { Theme } from "../settings/Theme";
import { TermList } from "../taxonomy/TermList";
import { Shell } from "../shell/Shell";
import { NewSite } from "../sites/NewSite";
import { Sites } from "../sites/Sites";
import { Tokens } from "../tokens/Tokens";
import { Trash as DocumentTrash } from "../trash/Trash";
import { Home } from "./Home";

// The component kit gallery exists only in dev: the dynamic import sits behind the DEV constant, so the production bundle drops it.
const Kit = import.meta.env.DEV ? lazy(() => import("../dev/Kit")) : null;

export function App() {
  return (
    <Routes>
      <Route path="/sign-in" element={<SignIn />} />
      <Route path="/reset" element={<Reset />} />
      <Route path="/invite" element={<Invite />} />
      {Kit && (
        <Route
          path="/_kit"
          element={
            <Suspense fallback={null}>
              <Kit />
            </Suspense>
          }
        />
      )}
      <Route element={<Shell />}>
        <Route index element={<Home />} />
        <Route path="c/:type" element={<EntryList />} />
        <Route path="c/:type/new" element={<EntryEditor />} />
        <Route path="c/:type/:id" element={<EntryEditor />} />
        <Route path="c/:type/:id/history" element={<History />} />
        <Route path="c/:type/:id/translate" element={<SideBySide />} />
        <Route path="t/:type" element={<TermList />} />
        <Route path="media" element={<Gated item="media"><Library /></Gated>} />
        <Route path="media/trash" element={<Gated item="media"><Trash /></Gated>} />
        <Route path="trash" element={<Gated item="trash" sticky><DocumentTrash /></Gated>} />
        <Route path="scheduled" element={<Gated item="scheduled" sticky><Scheduled /></Gated>} />
        <Route path="inbox" element={<Gated item="inbox"><Inbox /></Gated>} />
        <Route path="forms" element={<Gated item="forms"><FormsList /></Gated>} />
        <Route path="forms/:id" element={<Gated item="forms"><FormEditor /></Gated>} />
        <Route path="menus" element={<Gated item="menus"><Menus /></Gated>} />
        <Route path="settings/site" element={<SiteSettings />} />
        <Route path="settings/site/:group" element={<SiteSettings />} />
        <Route path="settings/domain" element={<Gated item="domain"><Domain /></Gated>} />
        <Route path="settings/theme" element={<Gated item="theme"><Theme /></Gated>} />
        <Route path="settings/texts" element={<Gated item="texts"><Texts /></Gated>} />
        <Route path="settings/modules" element={<Gated item="modules"><Modules /></Gated>} />
        <Route path="settings/languages" element={<Gated item="languages"><Languages /></Gated>} />
        <Route path="settings/redirects" element={<Gated item="redirects"><Redirects /></Gated>} />
        <Route path="settings/sites" element={<Gated item="sites"><Sites /></Gated>} />
        <Route path="settings/sites/new" element={<Gated item="sites"><NewSite /></Gated>} />
        <Route path="settings/people" element={<Gated item="people"><People /></Gated>} />
        <Route path="settings/roles" element={<Gated item="roles"><Roles /></Gated>} />
        <Route path="settings/jobs" element={<Gated item="jobs"><Jobs /></Gated>} />
        <Route path="settings/tokens" element={<Gated item="tokens"><Tokens /></Gated>} />
        <Route path="account" element={<Account />} />
        <Route path="x/:module/*" element={<ExtensionScreen />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  );
}
