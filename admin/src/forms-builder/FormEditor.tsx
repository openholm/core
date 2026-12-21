import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError } from "../api/errors";
import { ConflictBanner } from "../content/ConflictBanner";
import { t } from "../i18n/t";
import { NotFound } from "../shell/Placeholders";
import { useShell } from "../shell/context";
import { useLeaveGuard } from "../shell/useLeaveGuard";
import { Button, InlineAlert, Segmented, Skeleton, TextField, useConfirm, useToast } from "../ui";
import type { FormDetail, TestResult } from "./api";
import { formCalls, formKey, formsKey, useForm } from "./api";
import type { Draft } from "./draft";
import { fromDetail, keepErrors, localErrors, missingIn, signature, toBody } from "./draft";
import { FieldsCard } from "./FieldsCard";
import styles from "./forms-builder.module.css";
import { cleanTyped, looksLikeMail, NotifyCard } from "./NotifyCard";
import { SpamCard, UsedOnCard } from "./SideCards";

// /forms/:id, the form builder: fields, button and success texts, who is notified. The structure is one
// for every language; the switcher changes only the texts.
export function FormEditor() {
  const id = Number(useParams().id);
  // Not a form id at all (/forms/abc): there is nothing to load.
  if (!Number.isSafeInteger(id) || id <= 0) return <NotFound />;
  return <FormLoader id={id} />;
}

function FormLoader({ id }: { id: number }) {
  const { site } = useShell();
  const form = useForm(site.id, id);
  // "Reload" after a conflict starts the editor over from what the server has.
  const [shown, setShown] = useState<{ epoch: number; fresh?: FormDetail }>({ epoch: 0 });

  if (form.isError && form.error instanceof ApiError && form.error.status === 404) return <NotFound />;
  if (form.isError) {
    return (
      <div className={styles.page}>
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void form.refetch()}>{t("common.retry")}</Button>}>
          {t("formBuilder.loadFailed")}
        </InlineAlert>
      </div>
    );
  }
  if (!form.data) {
    return (
      <div className={styles.page} role="status" aria-label={t("ui.loading")}>
        <Skeleton height={240} />
      </div>
    );
  }
  const detail = shown.fresh ?? form.data;
  return <Editor key={shown.epoch} detail={detail} onReload={(fresh) => setShown((s) => ({ epoch: s.epoch + 1, fresh }))} />;
}

type Problem = { kind: "none" } | { kind: "invalid"; errors: Record<string, string> } | { kind: "conflict" };

// Where an error is said when it is not on screen: the language its pointer names.
const langOf = (pointer: string) => /\/(?:texts|labels)\/([^/]+)/.exec(pointer)?.[1];

function Editor({ detail, onReload }: { detail: FormDetail; onReload: (fresh: FormDetail) => void }) {
  const { site, manifest } = useShell();
  const client = useQueryClient();
  const navigate = useNavigate();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const calls = formCalls(site.id);

  const [draft, setDraft] = useState<Draft>(() => fromDetail(detail));
  // The draft as it is now, for a save whose answer comes after more typing.
  const draftRef = useRef(draft);
  draftRef.current = draft;
  // An address typed in the Notify card but not made a chip yet.
  const [typedEmail, setTypedEmail] = useState("");
  const [saved, setSaved] = useState(() => ({ name: detail.name, locales: detail.locales, signature: signature(fromDetail(detail)), version: detail.version, locked: detail.lockedKeys, usedOn: detail.usedOn, mail: detail.mail, telegram: detail.telegram, emails: detail.notifyEmails, chat: detail.telegramChatId }));
  const locales = saved.locales;
  const main = locales[0] ?? "";
  const [chosenLocale, setLocale] = useState(main);
  // A language the site dropped (the save answered without it) falls back to the main one.
  const locale = locales.includes(chosenLocale) ? chosenLocale : main;
  const [open, setOpen] = useState<ReadonlySet<number>>(new Set());
  const [problem, setProblem] = useState<Problem>({ kind: "none" });
  const [busy, setBusy] = useState(false);
  const [resolving, setResolving] = useState(false);
  const [deleteBlocked, setDeleteBlocked] = useState<number | null>(null);
  const [testing, setTesting] = useState(false);
  const [result, setResult] = useState<TestResult | null>(null);

  const dirty = signature(draft) !== saved.signature || cleanTyped(typedEmail) !== "";
  const guard = useLeaveGuard(dirty);
  const errors = problem.kind === "invalid" ? problem.errors : {};
  const lang = locale.toUpperCase();
  const notifyChanged = draft.emails.join("\n") !== saved.emails.join("\n") || draft.chat.trim() !== saved.chat || cleanTyped(typedEmail) !== "";
  const inboxOn = manifest.sections.some((s) => s.items.some((i) => i.id === "inbox"));

  // Only the refusals whose own value changed go away; the rest stay where they are.
  const dropErrors = (left: Record<string, string>) => setProblem(Object.keys(left).length > 0 ? { kind: "invalid", errors: left } : { kind: "none" });
  const edit = (next: Partial<Draft>) => {
    const after = { ...draft, ...next };
    setDraft(after);
    draftRef.current = after;
    if (problem.kind === "invalid") dropErrors(keepErrors(problem.errors, toBody(draft, locales, main, ""), toBody(after, locales, main, "")));
  };
  const type = (value: string) => {
    setTypedEmail(value);
    if (problem.kind === "invalid" && problem.errors["/notifyEmails"] !== undefined) {
      dropErrors(Object.fromEntries(Object.entries(problem.errors).filter(([k]) => k !== "/notifyEmails")));
    }
  };
  const setText = (key: "button" | "success", value: string) => edit({ texts: { ...draft.texts, [locale]: { ...draft.texts[locale], [key]: value } } });

  function adopt(next: FormDetail) {
    client.setQueryData(formKey(site.id, next.id), next);
    void client.invalidateQueries({ queryKey: formsKey(site.id) });
  }

  // Shows refusals and opens the rows that have one, so each is seen.
  function refuse(found: Record<string, string>, d: Draft) {
    setProblem({ kind: "invalid", errors: found });
    setOpen((o) => {
      const next = new Set(o);
      d.fields.forEach((f, i) => {
        if (Object.keys(found).some((k) => k.startsWith(`/fields/${i}/`))) next.add(f.uid);
      });
      return next;
    });
  }

  // Saves the draft (or over.draft, on over.version after a conflict). Typing may go on while the request is out.
  async function save(over?: { draft: Draft; version: string }) {
    if (busy) return;
    let sent = over?.draft ?? draft;
    // An address left typed goes with the save, as if Enter had made it a chip.
    const typed = cleanTyped(typedEmail);
    if (typed !== "") {
      if (!looksLikeMail(typed)) {
        refuse({ "/notifyEmails": t("formBuilder.notify.invalid") }, sent);
        return;
      }
      if (!sent.emails.some((e) => e.toLowerCase() === typed.toLowerCase())) sent = { ...sent, emails: [...sent.emails, typed] };
      setTypedEmail("");
      setDraft(sent);
      draftRef.current = sent;
    }
    const local = localErrors(sent);
    if (Object.keys(local).length > 0) {
      refuse(local, sent);
      return;
    }
    const sentSig = signature(sent);
    setBusy(true);
    try {
      const next = await calls.update(detail.id, toBody(sent, locales, main, over?.version ?? saved.version));
      const fresh = fromDetail(next);
      const now = draftRef.current;
      if (signature(now) === sentSig) {
        // Same rows stay open; the saved fields are the loaded ones now (their keys are the keys to protect).
        const openAt = now.fields.flatMap((f, i) => (open.has(f.uid) ? [i] : []));
        setDraft(fresh);
        setOpen(new Set(openAt.flatMap((i) => (fresh.fields[i] ? [fresh.fields[i].uid] : []))));
      } else {
        // Edited while the save was out: the edits stay. The fields that went out carry the keys they were saved with.
        const savedKey = new Map(sent.fields.map((f, i) => [f.uid, next.fields[i]?.key]));
        setDraft((d) => ({
          ...d,
          fields: d.fields.map((f) => {
            const key = savedKey.get(f.uid);
            return key === undefined ? f : { ...f, prevKey: key, keyTouched: true };
          }),
        }));
      }
      setSaved({ name: next.name, locales: next.locales, signature: signature(fresh), version: next.version, locked: next.lockedKeys, usedOn: next.usedOn, mail: next.mail, telegram: next.telegram, emails: next.notifyEmails, chat: next.telegramChatId });
      setProblem({ kind: "none" });
      adopt(next);
      toast.push({ message: t("formBuilder.saved"), tone: "success" });
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && err.code === "conflict") {
        setProblem({ kind: "conflict" });
      } else if (err instanceof ApiError && err.status === 422) {
        const found: Record<string, string> = {};
        for (const e of err.problem?.errors ?? []) if (e.location) found[e.location] ??= e.message ?? "";
        refuse(found, sent);
      } else {
        toast.push({ message: t("list.failed"), tone: "error" });
      }
    } finally {
      setBusy(false);
    }
  }

  // The conflict banner's two ways out; both read what the server has now.
  async function resolveConflict(keepMine: boolean) {
    if (resolving) return;
    setResolving(true);
    try {
      const fresh = await calls.get(detail.id);
      if (keepMine) {
        // Mine goes over the new version. A field whose loaded key the server no longer has is a new one now.
        const keys = new Set(fresh.fields.map((f) => f.key));
        const mine = { ...draftRef.current, fields: draftRef.current.fields.map((f) => (f.prevKey === "" || keys.has(f.prevKey) ? f : { ...f, prevKey: "" })) };
        setDraft(mine);
        draftRef.current = mine;
        setSaved((s) => ({ ...s, signature: signature(fromDetail(fresh)), locales: fresh.locales, version: fresh.version, locked: fresh.lockedKeys, usedOn: fresh.usedOn, mail: fresh.mail, telegram: fresh.telegram, emails: fresh.notifyEmails, chat: fresh.telegramChatId }));
        setProblem({ kind: "none" });
        setResolving(false);
        await save({ draft: mine, version: fresh.version });
      } else {
        adopt(fresh);
        onReload(fresh);
      }
    } catch {
      toast.push({ message: t("list.failed"), tone: "error" });
    } finally {
      setResolving(false);
    }
  }

  async function remove() {
    const pages = saved.usedOn.length;
    const ok = await confirm({
      title: t("formBuilder.delete.title", { name: saved.name }),
      message: <p className={styles.dialogText}>{pages === 0 ? t("formBuilder.delete.body") : pages === 1 ? t("formBuilder.delete.bodyUsed.one") : t("formBuilder.delete.bodyUsed.other", { n: pages })}</p>,
      confirmLabel: t("formBuilder.delete.button"),
      destructive: true,
    });
    if (!ok) return;
    try {
      const gone = await calls.remove(detail.id);
      guard.skip.current = true;
      client.removeQueries({ queryKey: formKey(site.id, detail.id) });
      void client.invalidateQueries({ queryKey: formsKey(site.id) });
      const n = gone.usedOn.length;
      toast.push({
        message: n === 0 ? t("formBuilder.deleted", { name: saved.name }) : t(n === 1 ? "formBuilder.deletedUsed.one" : "formBuilder.deletedUsed.other", { name: saved.name, n }),
        tone: "success",
      });
      void navigate("/forms");
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && err.code === "has_messages") {
        setDeleteBlocked(Number((err.problem as { messages?: number } | undefined)?.messages ?? 0));
      } else {
        toast.push({ message: t("list.failed"), tone: "error" });
      }
    }
  }

  async function test() {
    setTesting(true);
    setResult(null);
    try {
      setResult(await calls.test(detail.id));
    } catch {
      toast.push({ message: t("list.failed"), tone: "error" });
    } finally {
      setTesting(false);
    }
  }

  const options = locales.map((code) => ({
    value: code,
    label: code === main || missingIn(draft, code, main) === 0 ? code.toUpperCase() : t("formBuilder.locale", { lang: code.toUpperCase(), n: missingIn(draft, code, main) }),
  }));
  const own = draft.texts[locale] ?? {};
  const baseTexts = draft.texts[main] ?? {};
  const missingText = (k: "button" | "success") => locale !== main && (baseTexts[k] ?? "") !== "" && (own[k] ?? "") === "";
  // Refusals about a language that is not on screen have no field to sit at: the banner says them.
  const elsewhere = Object.entries(errors).filter(([k]) => {
    const l = langOf(k);
    return l !== undefined && l !== locale;
  });
  const count = Object.keys(errors).length;

  return (
    <div className={styles.page}>
      <h1 className={styles.srOnly}>{saved.name}</h1>
      <header className={styles.head}>
        <nav aria-label={t("ui.breadcrumbs.label")} className={styles.crumbs}>
          <Link to="/forms" className={styles.link}>
            {t("formList.title")}
          </Link>
          <span aria-hidden="true">/</span>
          <span aria-current="page">{saved.name}</span>
        </nav>
        <div className={styles.headRow}>
          <div className={styles.nameField}>
            <TextField label={t("formBuilder.name")} value={draft.name} maxLength={80} error={errors["/name"]} onChange={(e) => edit({ name: e.target.value })} />
          </div>
          {locales.length > 1 && <Segmented label={t("formBuilder.language")} options={options} value={locale} onChange={setLocale} />}
          <div className={styles.spacer} />
          {/* Save is disabled without changes; say why (a new form is saved when it is created). */}
          <span className={`${styles.muted} ${styles.saveState}`} aria-live="polite">
            {!dirty && !busy ? t("formBuilder.allSaved") : ""}
          </span>
          <Button variant="danger" onClick={() => void remove()}>
            {t("formBuilder.delete")}
          </Button>
          <Button variant="primary" loading={busy} disabled={!dirty} onClick={() => void save()}>
            {t("formBuilder.save")}
          </Button>
        </div>
      </header>
      {problem.kind === "conflict" && (
        <ConflictBanner
          busy={resolving}
          message={t("formBuilder.conflict")}
          hint={t("formBuilder.conflict.hint")}
          onReload={() => void resolveConflict(false)}
          onKeepMine={() => void resolveConflict(true)}
        />
      )}
      {problem.kind === "invalid" && (
        <InlineAlert tone="error">
          <p className={styles.alertLine}>
            <b>{count === 1 ? t("formBuilder.invalid.one") : t("formBuilder.invalid.other", { n: count })}</b> {t("formBuilder.invalid.body")}
          </p>
          {elsewhere.map(([k, message]) => (
            <p key={k} className={styles.alertLine}>
              {langOf(k)?.toUpperCase()} — {message}
            </p>
          ))}
        </InlineAlert>
      )}
      {deleteBlocked !== null && (
        <InlineAlert
          tone="error"
          action={
            inboxOn ? (
              <Link to={`/inbox?form=${detail.id}`} className={styles.link}>
                {t("formBuilder.delete.openInbox")}
              </Link>
            ) : undefined
          }
        >
          {deleteBlocked === 1 ? t("formBuilder.delete.blockedOne") : t("formBuilder.delete.blocked", { n: deleteBlocked })}
        </InlineAlert>
      )}
      <div className={styles.cols}>
        <div className={styles.colMain}>
          <FieldsCard
            fields={draft.fields}
            locale={locale}
            main={main}
            lockedKeys={saved.locked}
            open={open}
            onToggle={(uid) =>
              setOpen((o) => {
                const next = new Set(o);
                if (!next.delete(uid)) next.add(uid);
                return next;
              })
            }
            onOpen={(uid) => setOpen((o) => new Set(o).add(uid))}
            onChange={(fields) => edit({ fields })}
            errors={errors}
          />
          <section className={styles.card} aria-labelledby="button-title">
            <h2 id="button-title" className={styles.cardTitle}>
              {t("formBuilder.button")}
            </h2>
            <div className={styles.grid2}>
              <div className={missingText("button") ? styles.missing : undefined}>
                <TextField
                  label={t("formBuilder.buttonText", { lang })}
                  value={own.button ?? ""}
                  placeholder={locale === main ? undefined : baseTexts.button}
                  hint={missingText("button") ? t("formBuilder.missingIn", { lang }) : undefined}
                  error={errors[`/texts/${locale}/button`]}
                  onChange={(e) => setText("button", e.target.value)}
                />
              </div>
              <div className={missingText("success") ? styles.missing : undefined}>
                <TextField
                  label={t("formBuilder.successText", { lang })}
                  value={own.success ?? ""}
                  placeholder={locale === main ? undefined : baseTexts.success}
                  hint={missingText("success") ? t("formBuilder.missingIn", { lang }) : undefined}
                  error={errors[`/texts/${locale}/success`]}
                  onChange={(e) => setText("success", e.target.value)}
                />
              </div>
            </div>
          </section>
        </div>
        <div className={styles.colSide}>
          <NotifyCard
            emails={draft.emails}
            chat={draft.chat}
            mail={saved.mail}
            telegram={saved.telegram}
            onEmails={(emails) => edit({ emails })}
            onChat={(chat) => edit({ chat })}
            typed={typedEmail}
            onTyped={type}
            errors={errors}
            testable={!notifyChanged}
            testing={testing}
            result={result}
            onTest={() => void test()}
          />
          <SpamCard />
          <UsedOnCard pages={saved.usedOn} />
        </div>
      </div>
      {dialog}
      {guard.dialog}
    </div>
  );
}
