import { FileText, Inbox, Plus, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import { useEffect, useState } from "react";
import {
  Avatar,
  Breadcrumbs,
  Button,
  Checkbox,
  EmptyState,
  IconButton,
  InlineAlert,
  Menu,
  Modal,
  Repeater,
  Segmented,
  Select,
  Skeleton,
  StatusPill,
  Switch,
  Table,
  Tabs,
  TextArea,
  TextField,
  Toast,
  ToastProvider,
  useConfirm,
  useToast,
} from "../ui";
import type { PublicationStatus } from "../ui";
import styles from "./Kit.module.css";

// Dev-only gallery at /_kit. The demo text is fixture data for visual comparison with the design,
// so it is not routed through t() and must not reach the production bundle (see App.tsx).

type Theme = "light" | "dark" | "system";

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className={styles.section}>
      <h2 className={styles.heading}>{title}</h2>
      <div className={styles.row}>{children}</div>
    </section>
  );
}

const STATUSES: PublicationStatus[] = ["draft", "scheduled", "published", "changed", "unpublished", "trashed"];

interface Link {
  id: number;
  label: string;
  url: string;
}

function Interactive() {
  const [modal, setModal] = useState(false);
  const { confirm, dialog } = useConfirm();
  const toast = useToast();
  const [answer, setAnswer] = useState("");
  const [on, setOn] = useState(true);
  const [checked, setChecked] = useState(true);
  const [mode, setMode] = useState("edit");
  const [status, setStatus] = useState("beta");
  const [tab, setTab] = useState("doc");
  const [links, setLinks] = useState<Link[]>([
    { id: 1, label: "Documentation", url: "docs.example.com" },
    { id: 2, label: "Live demo", url: "demo.example.com" },
    { id: 3, label: "Changelog", url: "github.com/demo/quick-cart" },
  ]);
  const [next, setNext] = useState(4);

  return (
    <>
      <Section title="Buttons">
        <Button variant="primary">Publish</Button>
        <Button>Save now</Button>
        <Button variant="ghost">Cancel</Button>
        <Button variant="danger">Delete site</Button>
        <Button variant="primary" loading loadingLabel="Publishing…">
          Publish
        </Button>
        <Button variant="primary" disabled>
          Publish
        </Button>
        <Button size="sm">Small</Button>
        <Button size="lg" variant="primary">
          Large
        </Button>
        <Button icon={<Plus size={16} />}>New post</Button>
        <IconButton label="Delete" icon={<Trash2 size={16} />} />
        <IconButton label="Delete (secondary)" variant="secondary" icon={<Trash2 size={16} />} />
        <IconButton label="Delete (disabled)" icon={<Trash2 size={16} />} disabled />
      </Section>

      <Section title="Text fields">
        <div className={styles.col}>
          <TextField label="Title" placeholder="Post title" />
          <TextField label="Title" required hint="Required to publish. Drafts save without it." />
          <TextField label="Title" required error="Add a title — it’s the first thing readers see." />
          <TextField label="Module key" disabled defaultValue="quick-cart" hint="Can’t be changed here." />
        </div>
        <div className={styles.col}>
          <TextArea label="Meta description" maxLength={160} defaultValue="Shown in search results." hint="Shown in search results." />
          <TextArea
            label="Meta description"
            maxLength={20}
            defaultValue="This text is longer than twenty characters"
            error="21 characters too long."
          />
        </div>
      </Section>

      <Section title="Choice">
        <div className={styles.col}>
          <Select
            label="Product status"
            value={status}
            onChange={setStatus}
            options={[
              { value: "active", label: "Active" },
              { value: "beta", label: "Beta" },
              { value: "retired", label: "Retired", disabled: true },
            ]}
          />
          <Select label="Publisher kind" required value="" onChange={() => {}} options={[{ value: "a", label: "Author" }]} error="Choose who publishes the site." />
          <Select label="Locked" value="beta" onChange={() => {}} disabled options={[{ value: "beta", label: "Beta" }]} />
        </div>
        <div className={styles.col}>
          <Segmented
            label="Editor mode"
            value={mode}
            onChange={setMode}
            options={[
              { value: "edit", label: "Edit" },
              { value: "split", label: "Split" },
              { value: "preview", label: "Preview", disabled: true },
            ]}
          />
          <Switch label="Contact form" checked={on} onChange={setOn} />
          <Switch label="Disabled switch" checked={false} onChange={() => {}} disabled />
          <Checkbox label="Select all" checked={checked} onChange={setChecked} />
          <Checkbox label="Indeterminate" checked={false} indeterminate onChange={() => {}} />
          <Checkbox label="Disabled" checked onChange={() => {}} disabled />
        </div>
      </Section>

      <Section title="Structure">
        <div className={styles.wide}>
          <Breadcrumbs items={[{ label: "Posts", to: "/_kit" }, { label: "Привіт світ — тестовий пост" }]} />
          <Tabs
            label="Page sections"
            value={tab}
            onChange={setTab}
            items={[
              { id: "doc", label: "Document", content: <p>Document panel</p> },
              { id: "seo", label: "SEO", count: 1, content: <p>SEO panel</p> },
              { id: "hist", label: "History", disabled: true, content: null },
            ]}
          />
          <Repeater
            items={links}
            getKey={(l) => l.id}
            getLabel={(l) => l.label}
            renderItem={(l) => (
              <div className={styles.summary}>
                <strong>{l.label}</strong>
                <span>{l.url}</span>
              </div>
            )}
            onChange={setLinks}
            onAdd={() => {
              setLinks((all) => [...all, { id: next, label: `Link ${next}`, url: "example.com" }]);
              setNext((n) => n + 1);
            }}
            addLabel="Add link"
            max={4}
            empty={<EmptyState icon={<Inbox size={20} />} title="No links yet" />}
          />
        </div>
      </Section>

      <Section title="Table and menu">
        <div className={styles.wide}>
          <Table
            label="Posts"
            columns={[
              { key: "title", header: "Title", render: (r) => r.title },
              { key: "status", header: "Status", render: (r) => <StatusPill status={r.status} /> },
              { key: "author", header: "Author", render: (r) => <Avatar name={r.author} size="sm" /> },
            ]}
            rows={[
              { id: 1, title: "Go generics через рік", status: "published" as PublicationStatus, author: "Alex Doe" },
              { id: 2, title: "Привіт світ — тестовий пост", status: "changed" as PublicationStatus, author: "Alex Doe" },
              { id: 3, title: "PostgreSQL: часткові індекси", status: "draft" as PublicationStatus, author: "Olena M" },
            ]}
            getKey={(r) => r.id}
            rowLabel={(r) => r.title}
            rowActions={() => [
              { id: "dup", label: "Duplicate", onSelect: () => toast.push({ message: "Duplicated", tone: "success" }) },
              { id: "trash", label: "Move to trash", danger: true, icon: <Trash2 size={16} />, onSelect: () => {} },
            ]}
          />
          <Table label="Loading" columns={[{ key: "t", header: "Title", render: () => null }]} rows={[]} getKey={() => 0} loading />
          <Table
            label="Empty"
            columns={[{ key: "t", header: "Title", render: () => null }]}
            rows={[]}
            getKey={() => 0}
            empty={<EmptyState icon={<FileText size={20} />} title="No posts yet" description="Posts appear here in every language of the site." action={<Button variant="primary">Create your first post</Button>} />}
          />
        </div>
        <Menu label="Document actions" trigger="Document" align="start" items={[{ id: "a", label: "Duplicate", onSelect: () => {} }, { id: "b", label: "Disabled", disabled: true, onSelect: () => {} }, { id: "c", label: "Move to trash", danger: true, onSelect: () => {} }]} />
      </Section>

      <Section title="Overlays">
        <Button onClick={() => setModal(true)}>Open modal</Button>
        <Button
          onClick={async () => {
            const ok = await confirm({
              title: "Move to trash?",
              message: "The post can be restored from the trash for 30 days.",
              confirmLabel: "Move to trash",
              destructive: true,
            });
            setAnswer(ok ? "confirmed" : "cancelled");
          }}
        >
          Open destructive confirm
        </Button>
        {answer && <span>Answer: {answer}</span>}
        <Button onClick={() => toast.push({ message: "Saved as a new draft", tone: "success" })}>Success toast</Button>
        <Button onClick={() => toast.push({ message: "Couldn’t save. Try again.", tone: "error", action: { label: "Retry", onClick: () => {} } })}>Error toast</Button>
        <Button onClick={() => toast.push({ message: "Publishing 12 posts… 7 of 12", tone: "loading", timeout: 4000 })}>Loading toast</Button>
        <Modal
          open={modal}
          title="Add de-DE to “Головна”"
          onClose={() => setModal(false)}
          footer={
            <>
              <Button onClick={() => setModal(false)}>Cancel</Button>
              <Button variant="primary" onClick={() => setModal(false)}>
                Create draft
              </Button>
            </>
          }
        >
          <TextField label="Title" defaultValue="Startseite" />
        </Modal>
        {dialog}
      </Section>

      <Section title="Static toasts">
        <Toast message="Saved as a new draft" tone="success" timeout={0} />
        <Toast message="Link copied" tone="info" timeout={0} onDismiss={() => {}} />
        <Toast message="Couldn’t save. Retrying in 5 s." tone="error" timeout={0} action={{ label: "Details", onClick: () => {} }} />
      </Section>

      <Section title="Status and identity">
        {STATUSES.map((s) => (
          <StatusPill key={s} status={s} />
        ))}
        {STATUSES.map((s) => (
          <StatusPill key={`sm-${s}`} status={s} size="sm" />
        ))}
        <Avatar name="Alex Doe" size="xs" />
        <Avatar name="Olena M" size="sm" />
        <Avatar name="Ivan B" size="md" />
        <Avatar name="Maria E" size="lg" />
        <Avatar name="Alex Doe" size="xl" />
      </Section>

      <Section title="Feedback">
        <div className={styles.wide}>
          <InlineAlert tone="info">Price and platforms are shared by all languages.</InlineAlert>
          <InlineAlert tone="success">Theme connected · click-to-edit supported.</InlineAlert>
          <InlineAlert tone="warning" action={<Button size="sm">Compare</Button>}>
            Olena changed this page while you were editing.
          </InlineAlert>
          <InlineAlert tone="error" action={<Button size="sm">Retry now</Button>}>
            Scheduled publish failed at 2026-11-03 09:00.
          </InlineAlert>
          <div className={styles.skeletons}>
            <Skeleton shape="circle" />
            <Skeleton width="60%" />
            <Skeleton shape="block" />
          </div>
          <EmptyState
            icon={<Inbox size={20} />}
            title="Couldn’t load the media library"
            description="The server didn’t answer. Your work is safe."
            action={<Button>Retry</Button>}
          />
        </div>
      </Section>
    </>
  );
}

export default function Kit() {
  const [theme, setTheme] = useState<Theme>(() => (document.documentElement.dataset.theme as Theme | undefined) ?? "light");

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    return () => {
      delete document.documentElement.dataset.theme;
    };
  }, [theme]);

  return (
    <ToastProvider>
      <main className={styles.page}>
        <header className={styles.top}>
          <h1>Component kit</h1>
          <Segmented
            label="Theme"
            value={theme}
            onChange={(v) => setTheme(v as Theme)}
            options={[
              { value: "light", label: "Light" },
              { value: "dark", label: "Dark" },
              { value: "system", label: "System" },
            ]}
          />
        </header>
        <Interactive />
      </main>
    </ToastProvider>
  );
}
