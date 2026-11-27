import { checkDiagnostic } from "../lib/incidentText";
import { certificateDate, checkDate, timeOnly } from "../lib/format";
import { groupName, groupOption, matchesGroup } from "../lib/monitorGroups";
import { notice, errorMessage, type DisplayMessage } from "../lib/messages";
import Form from "../components/Form";
import MonitorIntervalEditor from "../components/MonitorIntervalEditor";
import {
  defaultMonitorInterval,
  monitorIntervalLabel,
  monitorKind,
  monitorKindIcon,
  monitorKindLabel,
  monitorKinds,
  validMonitorInterval,
  type MonitorKind,
} from "../lib/monitorKinds";
import { useEffect, useRef, useState } from "react";
import { createStore, useStore } from "zustand";
import Icon from "../components/Icon";
import Modal from "../components/Modal";
import SignalTrace from "../components/SignalTrace";
import StatusBadge from "../components/StatusBadge";
import { t, useI18n } from "../i18n";
import { classNames } from "../lib/react";
import {
  action,
  APIError,
  refreshAll,
  api,
  appStore,
  can,
  dateTime,
  latencyParts,
  notify,
  number,
  relative,
  runCheck,
  statusLabel,
  useApp,
  type Monitor,
  type CheckResult,
} from "../stores/app";
export default function MonitorsView() {
  const initialKind = monitorKind(
    appStore
      .getState()
      .data.monitors.find(
        (item) => item.id === appStore.getState().activeMonitor,
      )?.type ||
      monitorKinds.find((kind) =>
        appStore.getState().data.monitors.some((item) => item.type === kind),
      ) ||
      "HTTP",
  );
  const initialState = {
    query: "",
    availabilityPeriod: "24h",
    availability: {} as Record<string, number | null>,
    availabilityError: "" as DisplayMessage,
    type: initialKind,
    group: "",
    tab: "all",
    certificateSort: "asc" as "asc" | "desc",
    selected: [] as string[],
    creating: appStore.getState().createMonitorRequested,
    periodEditing: null as { ids: string[]; interval: number } | null,
    detailID: appStore.getState().activeMonitor,
    detailHistory: [] as CheckResult[],
    historyFor: "",
    historyError: "" as DisplayMessage,
    editing: null as { id: string; version: number } | null,
    archiving: null as Monitor | null,
    clearPassword: false,
    busy: false,
    error: "" as DisplayMessage,
    form: {
      name: "",
      target: "",
      type: initialKind,
      group: "",
      interval: defaultMonitorInterval[initialKind],
      timeout: 10,
      expected: 200,
      keyword: "",
      keywordInvert: false,
      latencyWarnMs: 0,
      threshold: 3,
      sslDays: 5,
      username: "",
      password: "",
      tls: false,
    },
  };
  type LocalState = typeof initialState;
  const [store] = useState(() => createStore<LocalState>(() => initialState));
  const viewState = useStore(store);
  const appState = useApp();
  useI18n();
  const availabilitySequence = useRef(0);
  const initialCategoryChosen = useRef(
    Boolean(appState.activeMonitor || appState.data.monitors.length),
  );
  useEffect(() => {
    if (initialCategoryChosen.current || !appState.data.monitors.length) return;
    initialCategoryChosen.current = true;
    store.setState({
      type:
        monitorKinds.find((kind) =>
          appState.data.monitors.some((item) => item.type === kind),
        ) || "HTTP",
    });
  }, [appState.data.monitors]);
  useEffect(() => {
    const request = ++availabilitySequence.current;
    let active = true;
    if (
      viewState.type !== "SSL" &&
      viewState.availabilityPeriod !== "24h" &&
      can("monitor:read")
    ) {
      const selectedHours = viewState.availabilityPeriod === "30d" ? 720 : 2160;
      void api<{ items: { monitorId: string; uptime: number | null }[] }>(
        `/monitors/availability?hours=${selectedHours}`,
      )
        .then((result) => {
          if (active && request === availabilitySequence.current)
            store.setState({
              availability: Object.fromEntries(
                result.items.map((item) => [item.monitorId, item.uptime]),
              ),
              availabilityError: "",
            });
        })
        .catch((error) => {
          if (active && request === availabilitySequence.current)
            store.setState({
              availability: {},
              availabilityError: errorMessage(error),
            });
        });
    }
    return () => {
      active = false;
    };
  }, [
    viewState.type,
    viewState.availabilityPeriod,
    appState.updatedAt,
    appState.user,
  ]);
  function uptime(m: Monitor) {
    return viewState.availabilityPeriod === "24h"
      ? m.uptime
      : (viewState.availability[m.id] ?? null);
  }
  const availabilityLabel =
    viewState.availabilityPeriod === "24h"
      ? t("24 小时可用率")
      : t("{p0} 天可用率", {
          p0: viewState.availabilityPeriod === "30d" ? 30 : 90,
        });

  useEffect(() => {
    if (appState.activeMonitor) {
      const target = appState.data.monitors.find(
        (item) => item.id === appState.activeMonitor,
      );
      if (target) {
        store.setState({
          type: monitorKind(target.type),
          detailID: target.id,
          query: "",
          group: "",
          tab: "all",
          selected: [],
        });
        appStore.setState({ activeMonitor: "" });
      }
    }
    if (appState.createMonitorRequested) {
      openCreate();
      appStore.setState({ createMonitorRequested: false });
    }
  }, [
    appState.activeMonitor,
    appState.createMonitorRequested,
    appState.data.monitors,
  ]);
  const getDetail = () =>
    appStore
      .getState()
      .data.monitors.find((m) => m.id === store.getState().detailID);
  const historyScope = `${getDetail()?.id || ""}:${getDetail()?.checkedAt || 0}`;
  useEffect(() => {
    const id = getDetail()?.id;
    let active = true;
    if (!id || !can("monitor:read")) return;
    void api<CheckResult[]>(`/monitors/${id}/history`)
      .then((detailHistory) => {
        if (active)
          store.setState({
            detailHistory,
            historyFor: historyScope,
            historyError: "",
          });
      })
      .catch((error) => {
        if (active)
          store.setState({
            detailHistory: [],
            historyFor: historyScope,
            historyError: errorMessage(error),
          });
      });
    return () => {
      active = false;
    };
  }, [historyScope, appState.user, appState.updatedAt]);
  const getCategoryMonitors = () =>
    appStore
      .getState()
      .data.monitors.filter((item) => item.type === store.getState().type);
  function changeKind(kind: MonitorKind) {
    initialCategoryChosen.current = true;
    store.setState({
      type: kind,
      query: "",
      group: "",
      tab: "all",
      selected: [],
      detailID: "",
      error: "",
      availabilityError: "",
    });
  }
  const getGroups = () => [
    ...new Set(getCategoryMonitors().map((m) => m.group)),
  ];
  const getTabs = () => [
    {
      key: "all",
      label: t("全部"),
      count: getCategoryMonitors().length,
    },
    {
      key: "healthy",
      label: t("正常"),
      count: getCategoryMonitors().filter((m) => m.status === "healthy").length,
    },
    {
      key: "attention",
      label: t("需关注"),
      count: getCategoryMonitors().filter((m) =>
        ["failed", "warning", "unknown"].includes(m.status),
      ).length,
    },
    {
      key: "paused",
      label: t("已暂停"),
      count: getCategoryMonitors().filter((m) => m.status === "paused").length,
    },
  ];
  const getFiltered = () => {
    const filtered = getCategoryMonitors().filter(
      (m) =>
        (!store.getState().query ||
          `${m.name} ${m.target}`
            .toLowerCase()
            .includes(store.getState().query.toLowerCase())) &&
        matchesGroup(m.group, store.getState().group) &&
        (store.getState().tab === "all" ||
          (store.getState().tab === "attention"
            ? ["failed", "warning", "unknown"].includes(m.status)
            : m.status === store.getState().tab)),
    );
    if (store.getState().type === "SSL") {
      const direction = store.getState().certificateSort === "asc" ? 1 : -1;
      filtered.sort((a, b) => {
        const aKnown = a.certificateExpiresAt > 0;
        const bKnown = b.certificateExpiresAt > 0;
        if (aKnown !== bKnown) return aKnown ? -1 : 1;
        return aKnown
          ? direction * (a.certificateExpiresAt - b.certificateExpiresAt)
          : 0;
      });
    }
    return filtered;
  };
  function selectAll(e: React.ChangeEvent<HTMLInputElement>) {
    store.setState({
      selected: (e.target as HTMLInputElement).checked
        ? getFiltered().map((m) => m.id)
        : [],
    });
  }
  async function toggle(m: Monitor) {
    await action(
      () =>
        api(`/monitors/${m.id}`, "PATCH", {
          version: m.version,
          enabled: !m.enabled,
        }),
      m.enabled ? notice("检测已暂停") : notice("已启用，等待真实检测"),
    );
  }
  function openCreate() {
    initialCategoryChosen.current = true;
    store.setState({
      creating: true,
      editing: null,
      clearPassword: false,
      error: "",
      form: {
        ...initialState.form,
        type: store.getState().type,
        interval: defaultMonitorInterval[store.getState().type],
      },
    });
  }
  function edit(m: Monitor) {
    store.setState({
      creating: true,
      detailID: "",
      editing: { id: m.id, version: m.version },
      clearPassword: false,
      error: "",
      form: {
        name: m.name,
        target: m.target,
        type: monitorKind(m.type),
        group: m.group,
        interval: m.interval,
        timeout: m.timeout,
        expected: m.expected,
        keyword: m.keyword || "",
        keywordInvert: m.keywordInvert || false,
        latencyWarnMs: m.latencyWarnMs || 0,
        threshold: m.threshold,
        sslDays: m.sslDays,
        username: m.username,
        password: "",
        tls: m.tls,
      },
    });
  }
  async function archive() {
    const m = store.getState().archiving;
    if (!m) return;
    store.setState({ busy: true, error: "" });
    try {
      await api(`/monitors/${m.id}`, "DELETE", { version: m.version });
      store.setState({ archiving: null, detailID: "" });
      await action(async () => {}, notice("检测目标已归档"));
    } catch (e) {
      store.setState({ error: errorMessage(e) });
      if (e instanceof APIError && e.status === 409) await refreshAll(true);
    } finally {
      store.setState({ busy: false });
    }
  }
  async function create() {
    store.setState({ error: "" });
    store.setState({ busy: true });
    try {
      const { editing, form, clearPassword } = store.getState();
      if (editing)
        await api(`/monitors/${editing.id}`, "PUT", {
          ...form,
          version: editing.version,
          clearPassword,
        });
      else await api("/monitors", "POST", form);
      store.setState({ creating: false });
      store.setState({ query: "" });
      store.setState({ tab: "all" });
      store.setState({ type: monitorKind(form.type), selected: [] });
      store.setState({ group: "" });
      store.setState((current) => ({ form: { ...current.form, name: "" } }));
      store.setState((current) => ({ form: { ...current.form, target: "" } }));
      store.setState((current) => ({
        form: { ...current.form, password: "" },
      }));
      await action(async () => {}, notice("检测目标已保存，调度器将自动执行"));
    } catch (e) {
      store.setState({ error: errorMessage(e) });
      if (e instanceof APIError && e.status === 409) await refreshAll(true);
    } finally {
      store.setState({ busy: false });
    }
  }
  function exportCSV() {
    const rows = [
      [
        t("名称"),
        t("类型"),
        t("目标"),
        t("状态"),
        t("分组"),
        t("最近检测"),
        ...(store.getState().type === "SSL"
          ? [t("证书到期时间"), t("剩余天数"), t("下次检测")]
          : []),
      ],
      ...getFiltered().map((m) => [
        m.name,
        m.type,
        m.target,
        statusLabel(m.status),
        groupName(m.group),
        dateTime(m.checkedAt),
        ...(store.getState().type === "SSL"
          ? [
              certificateExpiry(m),
              certificateRemaining(m),
              m.enabled ? dateTime(m.nextCheck) : t("已暂停"),
            ]
          : []),
      ]),
    ];
    const csv =
      "﻿" +
      rows
        .map((row) =>
          row
            .map(
              (value) =>
                '"' +
                (/^[=+@\-\t\r]/.test(value) ? "'" + value : value).replaceAll(
                  '"',
                  '""',
                ) +
                '"',
            )
            .join(","),
        )
        .join("\r\n");
    const url = URL.createObjectURL(
      new Blob([csv], { type: "text/csv;charset=utf-8" }),
    );
    const a = document.createElement("a");
    a.href = url;
    a.download = t("监控检测.csv");
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    notify(notice("已导出 {p0} 项检测", { p0: getFiltered().length }));
  }
  function resetFilter() {
    store.setState({ query: "" });
    store.setState({ group: "" });
    store.setState({ tab: "all" });
  }
  const certificateExpiry = (item: Monitor) =>
    item.certificateExpiresAt > 0
      ? dateTime(item.certificateExpiresAt)
      : t("尚无证书信息");
  const certificateRemaining = (item: Monitor) => {
    if (!item.certificateExpiresAt) return "—";
    const days = Math.ceil((item.certificateExpiresAt - Date.now()) / 86400000);
    return days > 0 ? t("剩余 {p0} 天", { p0: days }) : t("已过期");
  };
  async function applyIntervals() {
    const editing = store.getState().periodEditing;
    if (
      !editing ||
      store.getState().busy ||
      !can("monitor:update") ||
      !validMonitorInterval(editing.interval)
    )
      return;
    store.setState({ busy: true, error: "" });
    try {
      const result = await api<{ ok: boolean; updated: number }>(
        "/monitors/interval",
        "POST",
        editing,
      );
      store.setState({ periodEditing: null, selected: [] });
      await action(
        async () => {},
        notice("已更新 {p0} 项检测周期", { p0: result.updated }),
      );
    } catch (error) {
      store.setState({ error: errorMessage(error) });
      if (error instanceof APIError && error.status === 409)
        await refreshAll(true);
    } finally {
      store.setState({ busy: false });
    }
  }
  useEffect(() => {
    const ids = getCategoryMonitors().map((m) => m.id);
    store.setState({
      selected: store.getState().selected.filter((id) => ids.includes(id)),
    });
  }, [appState.data.monitors]);

  const detail = getDetail();
  const detailHistory =
    viewState.historyFor === historyScope
      ? viewState.detailHistory
      : detail?.history || [];
  const categoryMonitors = getCategoryMonitors();
  const isSSL = viewState.type === "SSL";
  const groups = getGroups();
  const tabs = getTabs();
  const filtered = getFiltered();
  const selected = new Set(viewState.selected);
  const checking = new Set(appState.checking);
  const allSelected =
    filtered.length > 0 && filtered.every((m) => selected.has(m.id));
  const enabledCategoryIDs = new Set(
    categoryMonitors.filter((m) => m.enabled).map((m) => m.id),
  );
  const selectedCheckIDs = viewState.selected.filter((id) =>
    enabledCategoryIDs.has(id),
  );
  const filteredCheckIDs = filtered.filter((m) => m.enabled).map((m) => m.id);
  const canCheckSelected = selectedCheckIDs.some((id) => !checking.has(id));
  const canCheckFiltered = filteredCheckIDs.some((id) => !checking.has(id));
  const selectedSubmitting = selectedCheckIDs.length > 0 && !canCheckSelected;
  const filteredSubmitting = filteredCheckIDs.length > 0 && !canCheckFiltered;
  return (
    <>
      <header className="page-head">
        <div className="page-title">
          <h1>{appState.pageTitle}</h1>
          <p>
            {t("{p0} 个检测目标，由当前服务器按设定间隔执行。", {
              p0: categoryMonitors.length,
            })}
          </p>
        </div>
        <div className="page-actions">
          <button
            disabled={!filtered.length}
            className="btn"
            onClick={() => {
              exportCSV();
            }}
          >
            <Icon name="Download"></Icon>
            {t("导出 CSV")}
          </button>
          {can("monitor:update") ? (
            <button
              className="btn primary"
              onClick={() => {
                openCreate();
              }}
            >
              <Icon name="Plus"></Icon>
              {t("新增检测")}
            </button>
          ) : null}
        </div>
      </header>
      {viewState.availabilityError && !isSSL ? (
        <p role="alert" className="error">
          {viewState.availabilityError}
        </p>
      ) : null}
      <div
        className="monitor-kind-tabs"
        role="tablist"
        aria-label={t("按检测类型分类")}
      >
        {monitorKinds.map((kind, index) => (
          <button
            key={kind}
            id={`monitor-kind-${kind}`}
            role="tab"
            aria-controls="monitor-kind-panel"
            aria-selected={viewState.type === kind}
            tabIndex={viewState.type === kind ? 0 : -1}
            onClick={() => changeKind(kind)}
            onKeyDown={(event) => {
              const next =
                event.key === "ArrowRight"
                  ? (index + 1) % monitorKinds.length
                  : event.key === "ArrowLeft"
                    ? (index + monitorKinds.length - 1) % monitorKinds.length
                    : event.key === "Home"
                      ? 0
                      : event.key === "End"
                        ? monitorKinds.length - 1
                        : -1;
              if (next < 0) return;
              event.preventDefault();
              changeKind(monitorKinds[next]);
              document
                .getElementById(`monitor-kind-${monitorKinds[next]}`)
                ?.focus();
            }}
          >
            <Icon name={monitorKindIcon[kind]} size={17} />
            {t(monitorKindLabel[kind])}
            <small>
              {
                appState.data.monitors.filter((item) => item.type === kind)
                  .length
              }
            </small>
          </button>
        ))}
      </div>
      <section
        className="panel"
        id="monitor-kind-panel"
        role="tabpanel"
        aria-labelledby={`monitor-kind-${viewState.type}`}
      >
        <div className="toolbar">
          <div role="group" aria-label={t("按状态筛选")} className="seg">
            <>
              {tabs.map((t) => (
                <button
                  key={t.key}
                  aria-pressed={viewState.tab === t.key}
                  className={classNames({ active: viewState.tab === t.key })}
                  onClick={() => {
                    store.setState({ tab: t.key });
                  }}
                >
                  {t.label}
                  <small>{t.count}</small>
                </button>
              ))}
            </>
          </div>
          <label className="search">
            <Icon name="Search" size={15}></Icon>
            <input
              placeholder={t("名称或目标地址")}
              aria-label={t("搜索检测目标")}
              value={viewState.query}
              onChange={(event) => {
                store.setState({ query: event.currentTarget.value });
              }}
            />
            {viewState.query ? (
              <button
                aria-label={t("清空搜索")}
                className="icon-btn sm"
                onClick={() => {
                  store.setState({ query: "" });
                }}
              >
                <Icon name="X" size={13}></Icon>
              </button>
            ) : null}
          </label>
          {!isSSL ? (
            <select
              aria-label={t("可用率周期")}
              value={viewState.availabilityPeriod}
              onChange={(event) =>
                store.setState({
                  availabilityPeriod: event.currentTarget.value,
                  availability: {},
                  availabilityError: "",
                })
              }
            >
              <option value="24h">{t("24 小时可用率")}</option>
              <option value="30d">{t("{p0} 天可用率", { p0: 30 })}</option>
              <option value="90d">{t("{p0} 天可用率", { p0: 90 })}</option>
            </select>
          ) : null}
          <select
            aria-label={t("分组")}
            value={viewState.group}
            onChange={(event) => {
              store.setState({ group: event.currentTarget.value });
            }}
          >
            <option value="">{t("全部分组")}</option>
            <>
              {groups.map((g) => (
                <option key={g} value={groupOption(g)}>
                  {groupName(g)}
                </option>
              ))}
            </>
          </select>
          <span className="spacer"></span>
          {can("monitor:run") ? (
            <button
              disabled={!canCheckFiltered}
              aria-busy={filteredSubmitting}
              className="btn"
              onClick={() => {
                runCheck(filteredCheckIDs);
              }}
            >
              <Icon
                name="RefreshCw"
                className={classNames({ spin: filteredSubmitting })}
              />
              {filteredSubmitting ? t("正在提交…") : t("检测筛选结果")}
            </button>
          ) : null}
        </div>
        {viewState.selected.length ? (
          <div className="selection-bar">
            <strong>
              {t("已选择 {p0} 项", { p0: viewState.selected.length })}
            </strong>
            {can("monitor:run") ? (
              <button
                className="link"
                disabled={!canCheckSelected}
                aria-busy={selectedSubmitting}
                onClick={() => {
                  runCheck(selectedCheckIDs);
                }}
              >
                {selectedSubmitting ? t("正在提交…") : t("立即检测")}
              </button>
            ) : null}
            {can("monitor:update") ? (
              <button
                className="link"
                onClick={() => {
                  const selected = getCategoryMonitors().filter((item) =>
                    store.getState().selected.includes(item.id),
                  );
                  if (selected.length)
                    store.setState({
                      periodEditing: {
                        ids: selected.map((item) => item.id),
                        interval: selected[0].interval,
                      },
                      error: "",
                    });
                }}
              >
                {t("批量修改周期")}
              </button>
            ) : null}
            <button
              className="link"
              onClick={() => {
                store.setState({ selected: [] });
              }}
            >
              {t("取消选择")}
            </button>
          </div>
        ) : null}
        {filtered.length ? (
          <div className="table-wrap">
            <table
              className={classNames("table monitor-table", {
                "certificate-table": isSSL,
              })}
            >
              <thead>
                <tr>
                  <th className="check-cell">
                    <input
                      type="checkbox"
                      checked={allSelected}
                      aria-label={t("选择当前列表全部检测")}
                      onChange={(event) => {
                        selectAll(event);
                      }}
                    />
                  </th>
                  <th>{t("检测目标")}</th>
                  <th>{t("状态")}</th>
                  {isSSL ? (
                    <>
                      <th>{t("证书到期时间")}</th>
                      <th
                        aria-sort={
                          viewState.certificateSort === "asc"
                            ? "ascending"
                            : "descending"
                        }
                      >
                        <button
                          type="button"
                          className="table-sort"
                          title={
                            viewState.certificateSort === "asc"
                              ? t("按剩余天数降序排序")
                              : t("按剩余天数升序排序")
                          }
                          onClick={() =>
                            store.setState((current) => ({
                              certificateSort:
                                current.certificateSort === "asc"
                                  ? "desc"
                                  : "asc",
                            }))
                          }
                        >
                          {t("剩余天数")}
                          <Icon
                            name={
                              viewState.certificateSort === "asc"
                                ? "ArrowUp"
                                : "ArrowDown"
                            }
                            size={14}
                          />
                        </button>
                      </th>
                    </>
                  ) : (
                    <>
                      <th className="num">{t("响应")}</th>
                      <th>{t("最近 32 次结果")}</th>
                      <th className="num">{availabilityLabel}</th>
                    </>
                  )}
                  <th>{t("最近检测")}</th>
                  {isSSL ? <th>{t("下次检测")}</th> : null}
                  <th className="actions">
                    <span className="sr-only">{t("操作")}</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                <>
                  {filtered.map((m) => (
                    <tr
                      key={m.id}
                      className={classNames({
                        selected: selected.has(m.id),
                      })}
                    >
                      <td className="check-cell c-check">
                        <input
                          type="checkbox"
                          value={m.id}
                          aria-label={t("选择{p0}", { p0: m.name })}
                          checked={selected.has(m.id)}
                          onChange={(event) => {
                            store.setState({
                              selected: event.currentTarget.checked
                                ? [...viewState.selected, m.id]
                                : viewState.selected.filter(
                                    (selectedValue) => selectedValue !== m.id,
                                  ),
                            });
                          }}
                        />
                      </td>
                      <td className="c-target">
                        <button
                          className="target"
                          onClick={() => {
                            store.setState({ detailID: m.id });
                          }}
                        >
                          <span className="target-text">
                            <strong>{m.name}</strong>
                            <small title={m.target}>{m.target}</small>
                          </span>
                        </button>
                      </td>
                      <td className="c-status">
                        <StatusBadge
                          status={m.status}
                          label={statusLabel(m.status)}
                        ></StatusBadge>
                      </td>
                      {isSSL ? (
                        <>
                          <td
                            className="c-expiry"
                            data-label={t("证书到期时间")}
                            title={
                              m.certificateExpiresAt > 0
                                ? dateTime(m.certificateExpiresAt)
                                : undefined
                            }
                          >
                            {certificateDate(m.certificateExpiresAt)}
                          </td>
                          <td
                            className="num c-remaining"
                            data-label={t("剩余天数")}
                          >
                            {certificateRemaining(m)}
                          </td>
                        </>
                      ) : (
                        <>
                          <td className="num c-latency">
                            {latencyParts(m.latency)[0]}
                            <small className="unit">
                              {latencyParts(m.latency)[1]}
                            </small>
                          </td>
                          <td className="c-trace">
                            <SignalTrace history={m.history}></SignalTrace>
                          </td>
                          <td className="num c-uptime">
                            {uptime(m) == null
                              ? "—"
                              : number(uptime(m), 2) + "%"}
                          </td>
                        </>
                      )}
                      <td
                        className="nowrap muted c-last"
                        data-label={t("最近检测")}
                        title={
                          isSSL && m.checkedAt
                            ? dateTime(m.checkedAt)
                            : undefined
                        }
                      >
                        {isSSL
                          ? m.checkedAt
                            ? checkDate(m.checkedAt)
                            : t("等待首次检测")
                          : relative(m.checkedAt)}
                      </td>
                      {isSSL ? (
                        <td
                          className="nowrap muted c-next"
                          data-label={t("下次检测")}
                          title={
                            m.enabled && m.nextCheck
                              ? dateTime(m.nextCheck)
                              : undefined
                          }
                        >
                          {m.enabled
                            ? m.nextCheck
                              ? checkDate(m.nextCheck)
                              : t("等待首次检测")
                            : t("已暂停")}
                        </td>
                      ) : null}
                      <td className="actions c-actions">
                        <div className="row-actions tight">
                          {can("monitor:run") ? (
                            <button
                              disabled={!m.enabled || checking.has(m.id)}
                              aria-label={t("立即检测{p0}", { p0: m.name })}
                              title={t("立即检测")}
                              className="icon-btn"
                              onClick={() => {
                                runCheck([m.id]);
                              }}
                            >
                              <Icon
                                name="RefreshCw"
                                size={15}
                                className={classNames({
                                  spin: checking.has(m.id),
                                })}
                              ></Icon>
                            </button>
                          ) : null}
                          {can("monitor:update") ? (
                            <button
                              aria-label={`${m.enabled ? t("暂停") : t("启用")}${m.name}`}
                              title={m.enabled ? t("暂停检测") : t("启用检测")}
                              className="icon-btn"
                              onClick={() => {
                                toggle(m);
                              }}
                            >
                              <Icon
                                name={m.enabled ? "Pause" : "Play"}
                                size={15}
                              ></Icon>
                            </button>
                          ) : null}
                          {can("monitor:update") ? (
                            <>
                              <button
                                className="icon-btn"
                                aria-label={t("编辑检测{p0}", { p0: m.name })}
                                title={t("编辑检测")}
                                onClick={() => edit(m)}
                              >
                                <Icon name="Pencil" size={15} />
                              </button>
                              <button
                                className="icon-btn"
                                aria-label={t("归档检测{p0}", { p0: m.name })}
                                title={t("归档检测目标")}
                                onClick={() =>
                                  store.setState({
                                    archiving: { ...m },
                                    error: "",
                                  })
                                }
                              >
                                <Icon name="Archive" size={15} />
                              </button>
                            </>
                          ) : null}
                          {!can("monitor:run") && !can("monitor:update") ? (
                            <span className="muted">{t("只读")}</span>
                          ) : null}
                        </div>
                      </td>
                    </tr>
                  ))}
                </>
              </tbody>
            </table>
          </div>
        ) : (
          <div className="empty">
            <Icon name="Radar" size={28}></Icon>
            <h3>
              {categoryMonitors.length
                ? t("没有匹配的检测目标")
                : t("添加第一个检测目标")}
            </h3>
            <p>
              {categoryMonitors.length
                ? t("换个关键词，或清除筛选条件。")
                : t("当前分类尚无检测目标。")}
            </p>
            {categoryMonitors.length ? (
              <button
                className="btn"
                onClick={() => {
                  resetFilter();
                }}
              >
                {t("清除筛选")}
              </button>
            ) : can("monitor:update") ? (
              <button
                className="btn primary"
                onClick={() => {
                  openCreate();
                }}
              >
                <Icon name="Plus"></Icon>
                {t("新增检测")}
              </button>
            ) : null}
          </div>
        )}
        {filtered.length ? (
          <footer className="panel-foot">
            <span>
              {t("显示 {p0} / {p1} 项", {
                p0: filtered.length,
                p1: categoryMonitors.length,
              })}
            </span>
            {!isSSL ? (
              <span>{t("信号条从左到右由旧到新，异常越严重柱越高")}</span>
            ) : null}
          </footer>
        ) : null}
      </section>
      <p className="note page-note">
        <Icon name="Info" size={14}></Icon>
        {isSSL
          ? t(
              "已验证的过期证书仍会显示到期时间。无法取得证书信息时显示未知，可在历史查看上次结果。",
            )
          : viewState.availabilityPeriod === "24h"
            ? t(
                "可用率按近 24 小时的成功次数计算，尚无检测时显示“—”。暂停检测不会把未恢复的告警标记为正常。",
              )
            : t(
                "长期可用率按实际检测次数加权，窗口起点按 UTC 整点对齐；无采样显示“—”，不会补算为正常。",
              )}
      </p>
      {viewState.creating ? (
        <Modal
          title={viewState.editing ? t("编辑检测") : t("新增检测")}
          subtitle={t("检测由当前服务器执行，请确认服务器能访问目标地址。")}
          wide
          onClose={() => {
            !viewState.busy && store.setState({ creating: false });
          }}
          footer={
            <>
              <button
                disabled={viewState.busy}
                className="btn"
                onClick={() => {
                  store.setState({ creating: false });
                }}
              >
                {t("取消")}
              </button>
              <button
                form="monitor-form"
                type="submit"
                disabled={
                  viewState.busy ||
                  !validMonitorInterval(viewState.form.interval)
                }
                className="btn primary"
              >
                {viewState.busy
                  ? t("正在保存…")
                  : viewState.editing
                    ? t("保存")
                    : t("创建检测")}
              </button>
            </>
          }
        >
          <Form
            id="monitor-form"
            className="form"
            onSubmit={(event) => {
              event.preventDefault();
              create();
            }}
          >
            {viewState.editing ? (
              <label className="field">
                {t("类型")}
                <select
                  value={viewState.form.type}
                  onChange={(event) =>
                    store.setState((current) => ({
                      form: {
                        ...current.form,
                        type: monitorKind(event.currentTarget.value),
                      },
                    }))
                  }
                >
                  {monitorKinds.map((kind) => (
                    <option key={kind} value={kind}>
                      {t(monitorKindLabel[kind])}
                    </option>
                  ))}
                </select>
              </label>
            ) : (
              <div className="monitor-form-kind">
                <Icon name={monitorKindIcon[viewState.form.type]} size={18} />
                <strong>{t(monitorKindLabel[viewState.form.type])}</strong>
              </div>
            )}
            <div className="form-grid">
              <label className="field">
                {t("名称")}
                <input
                  required
                  maxLength={100}
                  placeholder={t("例如：订单服务")}
                  value={viewState.form.name}
                  onChange={(event) => {
                    store.setState((current) => ({
                      form: {
                        ...current.form,
                        name: event.currentTarget.value,
                      },
                    }));
                  }}
                />
              </label>
              <label className="field">
                {t("分组")}
                <input
                  maxLength={80}
                  placeholder={t("默认分组")}
                  value={viewState.form.group}
                  onChange={(event) => {
                    store.setState((current) => ({
                      form: {
                        ...current.form,
                        group: event.currentTarget.value,
                      },
                    }));
                  }}
                />
              </label>
            </div>
            <label className="field">
              {t("目标地址")}
              <input
                required
                placeholder={
                  viewState.form.type === "HTTP"
                    ? "https://api.example.com/health"
                    : "example.com:443"
                }
                className="mono"
                value={viewState.form.target}
                onChange={(event) => {
                  store.setState((current) => ({
                    form: {
                      ...current.form,
                      target: event.currentTarget.value,
                    },
                  }));
                }}
              />
              <small>
                {viewState.form.type === "HTTP"
                  ? t("支持 HTTP 与 HTTPS，HTTPS 会校验证书。")
                  : t("填写域名或 IP 加端口，IPv6 地址写成 [地址]:端口。")}
              </small>
            </label>
            <div className="form-grid three">
              <MonitorIntervalEditor
                key={`${viewState.editing?.id || "new"}:${viewState.form.type}`}
                value={viewState.form.interval}
                disabled={viewState.busy}
                onChange={(interval) =>
                  store.setState((current) => ({
                    form: { ...current.form, interval },
                  }))
                }
              />
              <label className="field">
                {t("超时（秒）")}
                <input
                  type="number"
                  min="1"
                  max="30"
                  required
                  value={viewState.form.timeout}
                  onChange={(event) => {
                    store.setState((current) => ({
                      form: {
                        ...current.form,
                        timeout: Number(event.currentTarget.value),
                      },
                    }));
                  }}
                />
              </label>
              {viewState.form.type !== "SSL" ? (
                <label className="field">
                  {t("连续异常几次告警")}
                  <input
                    type="number"
                    min="1"
                    max="10"
                    required
                    value={viewState.form.threshold}
                    onChange={(event) => {
                      store.setState((current) => ({
                        form: {
                          ...current.form,
                          threshold: Number(event.currentTarget.value),
                        },
                      }));
                    }}
                  />
                </label>
              ) : null}
            </div>
            {viewState.form.type === "HTTP" ? (
              <label className="field">
                {t("预期状态码")}
                <input
                  type="number"
                  min="100"
                  max="599"
                  required
                  value={viewState.form.expected}
                  onChange={(event) => {
                    store.setState((current) => ({
                      form: {
                        ...current.form,
                        expected: Number(event.currentTarget.value),
                      },
                    }));
                  }}
                />
              </label>
            ) : null}
            {viewState.form.type === "HTTP" ? (
              <>
                <label className="field">
                  {t("响应关键字")}
                  <input
                    value={viewState.form.keyword}
                    onChange={(event) => {
                      store.setState((current) => ({
                        form: {
                          ...current.form,
                          keyword: event.currentTarget.value,
                        },
                      }));
                    }}
                  />
                  <small>
                    {t(
                      "留空不检查；最多 1024 字节，仅匹配响应体前 1 MiB，区分大小写。",
                    )}
                  </small>
                </label>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={viewState.form.keywordInvert}
                    onChange={(event) => {
                      store.setState((current) => ({
                        form: {
                          ...current.form,
                          keywordInvert: event.currentTarget.checked,
                        },
                      }));
                    }}
                  />
                  {t("响应不应包含关键字")}
                </label>
                <label className="field">
                  {t("耗时警告阈值（毫秒）")}
                  <input
                    type="number"
                    min="0"
                    max="30000"
                    required
                    value={viewState.form.latencyWarnMs}
                    onChange={(event) => {
                      store.setState((current) => ({
                        form: {
                          ...current.form,
                          latencyWarnMs: Number(event.currentTarget.value),
                        },
                      }));
                    }}
                  />
                  <small>
                    {t("0 表示关闭。连接、状态码或关键字失败优先于耗时警告。")}
                  </small>
                </label>
              </>
            ) : null}
            {viewState.form.type === "SSL" ? (
              <label className="field">
                {t("证书到期前几天提醒")}
                <input
                  type="number"
                  min="1"
                  max="90"
                  required
                  value={viewState.form.sslDays}
                  onChange={(event) => {
                    store.setState((current) => ({
                      form: {
                        ...current.form,
                        sslDays: Number(event.currentTarget.value),
                      },
                    }));
                  }}
                />
              </label>
            ) : null}
            {viewState.form.type === "MySQL" ||
            viewState.form.type === "Redis" ? (
              <>
                <div className="form-grid">
                  <label className="field">
                    {viewState.form.type === "MySQL"
                      ? t("数据库用户名")
                      : t("用户名（可选）")}
                    <input
                      required={viewState.form.type === "MySQL"}
                      autoComplete="off"
                      value={viewState.form.username}
                      onChange={(event) => {
                        store.setState((current) => ({
                          form: {
                            ...current.form,
                            username: event.currentTarget.value,
                          },
                        }));
                      }}
                    />
                  </label>
                  <label className="field">
                    {t("密码")}
                    <input
                      type="password"
                      autoComplete="new-password"
                      disabled={viewState.clearPassword}
                      value={viewState.form.password}
                      onChange={(event) => {
                        store.setState((current) => ({
                          form: {
                            ...current.form,
                            password: event.currentTarget.value,
                          },
                        }));
                      }}
                    />
                    <small>
                      {viewState.editing
                        ? t("留空保持已保存凭据不变")
                        : t("加密保存，接口不会返回明文。")}
                    </small>
                  </label>
                </div>
                {viewState.editing ? (
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={viewState.clearPassword}
                      onChange={(event) =>
                        store.setState({
                          clearPassword: event.currentTarget.checked,
                        })
                      }
                    />
                    {t("清除已保存凭据")}
                  </label>
                ) : null}
                <label className="check">
                  <input
                    type="checkbox"
                    checked={viewState.form.tls}
                    onChange={(event) => {
                      store.setState((current) => ({
                        form: {
                          ...current.form,
                          tls: event.currentTarget.checked,
                        },
                      }));
                    }}
                  />
                  {t("使用 TLS 连接并校验证书")}
                </label>
              </>
            ) : null}
            <p className="note">
              <Icon name="Info" size={14}></Icon>
              {viewState.form.type === "SSL"
                ? t(
                    "SSL 临期立即预警；连接失败后每 60 秒复查，复查两次仍失败才确认故障。",
                  )
                : t(
                    "连续异常达到设定次数后创建告警，之后一次检测成功即自动恢复。",
                  )}
            </p>
            {viewState.error ? (
              <p role="alert" className="form-error">
                {viewState.error}
              </p>
            ) : null}
          </Form>
        </Modal>
      ) : null}
      {viewState.periodEditing ? (
        <Modal
          title={t("批量修改周期")}
          onClose={() => {
            if (!viewState.busy) store.setState({ periodEditing: null });
          }}
          footer={
            <>
              <button
                type="button"
                className="btn"
                disabled={viewState.busy}
                onClick={() => store.setState({ periodEditing: null })}
              >
                {t("取消")}
              </button>
              <button
                type="submit"
                form="monitor-period-form"
                className="btn primary"
                disabled={
                  viewState.busy ||
                  !validMonitorInterval(viewState.periodEditing.interval)
                }
              >
                {viewState.busy ? t("正在保存…") : t("应用周期")}
              </button>
            </>
          }
        >
          <Form
            id="monitor-period-form"
            className="form"
            onSubmit={(event) => {
              event.preventDefault();
              void applyIntervals();
            }}
          >
            <p>
              {t("修改已选 {p0} 项检测的周期", {
                p0: viewState.periodEditing.ids.length,
              })}
            </p>
            <MonitorIntervalEditor
              value={viewState.periodEditing.interval}
              disabled={viewState.busy}
              onChange={(interval) =>
                store.setState((current) => ({
                  periodEditing: current.periodEditing
                    ? { ...current.periodEditing, interval }
                    : null,
                }))
              }
            />
            <p className="note">
              {t("修改周期只影响所选目标，不会改变告警阈值。")}
            </p>
            {!validMonitorInterval(viewState.periodEditing.interval) ? (
              <p role="alert" className="form-error">
                {t("检测周期须为 15 秒至 1 天。")}
              </p>
            ) : null}
            {viewState.error ? (
              <p role="alert" className="form-error">
                {viewState.error}
              </p>
            ) : null}
          </Form>
        </Modal>
      ) : null}
      {viewState.archiving ? (
        <Modal
          title={t("归档检测目标")}
          onClose={() => {
            if (!viewState.busy) store.setState({ archiving: null });
          }}
          footer={
            <>
              <button
                className="btn"
                disabled={viewState.busy}
                onClick={() => store.setState({ archiving: null })}
              >
                {t("取消")}
              </button>
              <button
                className="btn danger"
                disabled={viewState.busy}
                onClick={archive}
              >
                {t("确认归档")}
              </button>
            </>
          }
        >
          <p>
            {t("归档 {p0} 后将停止检测，历史记录和未恢复告警仍会保留。", {
              p0: viewState.archiving.name,
            })}
          </p>
          {viewState.error ? (
            <p role="alert" className="form-error">
              {viewState.error}
            </p>
          ) : null}
        </Modal>
      ) : null}
      {detail ? (
        <Modal
          drawer
          title={detail.name}
          subtitle={t("{p0} 检测，{p1}", {
            p0: detail.type,
            p1: groupName(detail.group),
          })}
          onClose={() => {
            store.setState({ detailID: "" });
          }}
          footer={
            <>
              {can("monitor:update") ? (
                <button
                  className="btn"
                  onClick={() => {
                    toggle(detail);
                  }}
                >
                  <Icon name={detail.enabled ? "Pause" : "Play"}></Icon>
                  {detail.enabled ? t("暂停检测") : t("启用检测")}
                </button>
              ) : null}
              <span className="grow"></span>
              <button
                className="btn"
                onClick={() => {
                  store.setState({ detailID: "" });
                }}
              >
                {t("关闭")}
              </button>
              {can("monitor:run") ? (
                <button
                  disabled={!detail.enabled || checking.has(detail.id)}
                  className="btn primary"
                  onClick={() => {
                    runCheck([detail.id]);
                  }}
                >
                  <Icon
                    name="RefreshCw"
                    className={classNames({
                      spin: checking.has(detail.id),
                    })}
                  ></Icon>
                  {t("立即检测")}
                </button>
              ) : null}
            </>
          }
        >
          <div className="drawer-status">
            <StatusBadge
              status={detail.status}
              label={statusLabel(detail.status)}
            ></StatusBadge>
            <span className="muted">
              {detail.checkedAt
                ? t("最近检测 {p0}", { p0: dateTime(detail.checkedAt) })
                : t("等待首次检测")}
            </span>
          </div>
          <div>
            <h3 className="section-title">{t("最近 32 次结果")}</h3>
            <SignalTrace history={detail.history}></SignalTrace>
          </div>
          <dl className="kv rows">
            <div>
              <dt>{t("目标地址")}</dt>
              <dd className="mono">{detail.target}</dd>
            </div>
            <div>
              <dt>{t("最近诊断")}</dt>
              <dd>{checkDiagnostic(detail.detail) || t("等待首次检测")}</dd>
            </div>
            {detail.type === "SSL" ? (
              <>
                <div>
                  <dt>{t("证书到期时间")}</dt>
                  <dd>{certificateExpiry(detail)}</dd>
                </div>
                <div>
                  <dt>{t("剩余天数")}</dt>
                  <dd>{certificateRemaining(detail)}</dd>
                </div>
              </>
            ) : (
              <>
                <div>
                  <dt>{t("响应时间")}</dt>
                  <dd className="num">
                    {latencyParts(detail.latency).join(" ")}
                  </dd>
                </div>
                <div>
                  <dt>{availabilityLabel}</dt>
                  <dd className="num">
                    {uptime(detail) == null
                      ? "—"
                      : number(uptime(detail), 2) + "%"}
                  </dd>
                </div>
              </>
            )}
            <div>
              <dt>{t("检测间隔")}</dt>
              <dd>{monitorIntervalLabel(detail.interval)}</dd>
            </div>
            <div>
              <dt>{t("超时（秒）")}</dt>
              <dd>{detail.timeout}</dd>
            </div>
            <div>
              <dt>{t("告警条件")}</dt>
              <dd>
                {detail.type === "SSL"
                  ? t(
                      "SSL 临期立即预警；连接失败后每 60 秒复查，复查两次仍失败才确认故障。",
                    )
                  : t("连续 {p0} 次异常", { p0: detail.threshold })}
              </dd>
            </div>
            {detail.type === "HTTP" ? (
              <div>
                <dt>{t("预期状态码")}</dt>
                <dd>{detail.expected}</dd>
              </div>
            ) : null}
            {detail.type === "SSL" ? (
              <div>
                <dt>{t("到期提醒")}</dt>
                <dd>{t("提前 {p0} 天", { p0: detail.sslDays })}</dd>
              </div>
            ) : null}
            <div>
              <dt>{t("下次检测")}</dt>
              <dd>
                {detail.enabled ? dateTime(detail.nextCheck) : t("已暂停")}
              </dd>
            </div>
            <div>
              <dt>{t("执行位置")}</dt>
              <dd>{t("当前服务器")}</dd>
            </div>
          </dl>
          <div>
            <h3 className="section-title">{t("检测记录")}</h3>
            {viewState.historyFor === historyScope && viewState.historyError ? (
              <p role="alert" className="error-text">
                {viewState.historyError}
              </p>
            ) : null}
            {detailHistory.length ? (
              <ol className="history-list">
                <>
                  {detailHistory.slice(0, 12).map((h) => (
                    <li key={h.at}>
                      <time>{timeOnly(h.at)}</time>
                      <span className="state-text">
                        <StatusBadge
                          status={h.state}
                          label={statusLabel(h.state)}
                        ></StatusBadge>
                        <span
                          title={checkDiagnostic(h.detail)}
                          className="detail"
                        >
                          {checkDiagnostic(h.detail)}
                        </span>
                      </span>
                      <span className="num">
                        {latencyParts(h.latency).join(" ")}
                      </span>
                    </li>
                  ))}
                </>
              </ol>
            ) : (
              <p className="muted">{t("还没有检测记录。")}</p>
            )}
          </div>
        </Modal>
      ) : null}
    </>
  );
}
