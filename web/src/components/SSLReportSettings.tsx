import { useEffect, useId, useRef, useState } from "react";
import { t, useI18n } from "../i18n";
import { errorMessage, notice, type DisplayMessage } from "../lib/messages";
import { APIError, api, can, dateTime, notify } from "../stores/app";
import Form from "./Form";
import Icon from "./Icon";
import StatusBadge from "./StatusBadge";

interface ReportDraft {
  enabled: boolean;
  timezone: string;
  channelIds: string[];
}

interface ReportSettings extends ReportDraft {
  version: number;
  nextRunAt: number;
}

export default function SSLReportSettings({
  channels,
}: {
  channels: readonly { id: string; name: string; enabled: boolean }[];
}) {
  useI18n();
  const headingId = useId();
  const timezoneId = useId();
  const timezoneHint = useId();
  const sequence = useRef(0);
  const [settings, setSettings] = useState<ReportSettings>();
  const [draft, setDraft] = useState<ReportDraft>();
  const [working, setWorking] = useState<"loading" | "saving" | undefined>(
    "loading",
  );
  const [error, setError] = useState<DisplayMessage>("");
  const [stale, setStale] = useState(false);

  async function load() {
    const current = ++sequence.current;
    setWorking("loading");
    setError("");
    try {
      const settings = await api<ReportSettings>("/notification-ssl-report");
      if (current !== sequence.current) return;
      setSettings(settings);
      setDraft(undefined);
      setStale(false);
    } catch (error) {
      if (current === sequence.current) setError(errorMessage(error));
    } finally {
      if (current === sequence.current) setWorking(undefined);
    }
  }

  useEffect(() => {
    void load();
    return () => {
      sequence.current++;
    };
  }, []);

  const value = draft ?? settings;
  const enabledChannels = channels.filter((channel) => channel.enabled);
  const channelIds =
    value?.channelIds.filter((id) =>
      enabledChannels.some((channel) => channel.id === id),
    ) ?? [];
  const canSave = Boolean(
    !working &&
      !stale &&
      draft?.timezone.trim() &&
      (!draft.enabled || channelIds.length),
  );

  async function save() {
    if (!settings || !draft || !canSave || !can("notification:manage")) return;
    const current = ++sequence.current;
    setWorking("saving");
    setError("");
    try {
      const result = await api<ReportSettings>(
        "/notification-ssl-report",
        "PATCH",
        {
          enabled: draft.enabled,
          timezone: draft.timezone.trim(),
          channelIds,
          version: settings.version,
        },
      );
      if (current !== sequence.current) return;
      setSettings(result);
      setDraft(undefined);
      notify(notice("SSL 证书日报设置已保存"));
    } catch (error) {
      if (current !== sequence.current) return;
      setError(errorMessage(error));
      if (error instanceof APIError && error.status === 409) setStale(true);
    } finally {
      if (current === sequence.current) setWorking(undefined);
    }
  }

  return (
    <section className="panel ssl-report-settings" aria-labelledby={headingId}>
      <header className="panel-head ruled">
        <div>
          <h2 id={headingId}>{t("SSL 证书日报")}</h2>
          <p>{t("每天在所选时区的 10:00 发送最新证书检测结果的汇总。")}</p>
        </div>
        <div className="panel-tools">
          {settings ? (
            <StatusBadge
              status={settings.enabled ? "enabled" : "disabled"}
              label={settings.enabled ? t("已启用") : t("已停用")}
            />
          ) : null}
          <button
            type="button"
            className="btn sm"
            disabled={Boolean(working)}
            onClick={load}
          >
            <Icon name="RefreshCw" />
            {t("重新读取")}
          </button>
        </div>
      </header>
      <div className="panel-body pad form">
        {error ? (
          <p role="alert" className="form-error">
            {error}
          </p>
        ) : null}
        {value && settings ? (
          <Form
            onSubmit={(event) => {
              event.preventDefault();
              void save();
            }}
          >
            <fieldset disabled={Boolean(working) || stale} className="form">
              <label className="check">
                <input
                  type="checkbox"
                  checked={value.enabled}
                  onChange={(event) =>
                    setDraft({ ...value, enabled: event.currentTarget.checked })
                  }
                />
                {t("启用 SSL 证书日报")}
              </label>
              <div className="form-grid">
                <div className="field">
                  <label htmlFor={timezoneId}>{t("发送时区")}</label>
                  <input
                    id={timezoneId}
                    required
                    autoComplete="off"
                    spellCheck={false}
                    aria-describedby={timezoneHint}
                    value={value.timezone}
                    onChange={(event) =>
                      setDraft({
                        ...value,
                        timezone: event.currentTarget.value,
                      })
                    }
                  />
                  <small id={timezoneHint}>
                    {t("填写 IANA 时区，例如 Asia/Shanghai。")}
                  </small>
                </div>
              </div>
              <fieldset className="field">
                <legend className="field-label">{t("日报接收渠道")}</legend>
                {enabledChannels.length ? (
                  <div className="choice-group">
                    {enabledChannels.map(({ id, name }) => (
                      <label key={id} className="choice">
                        <input
                          type="checkbox"
                          checked={channelIds.includes(id)}
                          onChange={(event) =>
                            setDraft({
                              ...value,
                              channelIds: event.currentTarget.checked
                                ? [...channelIds, id]
                                : channelIds.filter(
                                    (selected) => selected !== id,
                                  ),
                            })
                          }
                        />
                        <span>{name}</span>
                      </label>
                    ))}
                  </div>
                ) : (
                  <p className="field-help">{t("请先添加或启用通知渠道。")}</p>
                )}
                {value.enabled &&
                enabledChannels.length > 0 &&
                !channelIds.length ? (
                  <p className="field-help">{t("请为日报勾选接收渠道。")}</p>
                ) : null}
              </fieldset>
              <p className="note">
                {t(
                  "邮件包含完整明细，聊天机器人接收摘要。发送结果可在投递记录中查看。",
                )}
              </p>
              {settings.nextRunAt > 0 ? (
                <dl className="kv rows">
                  <div>
                    <dt>{t("下次发送（本地时间）")}</dt>
                    <dd>{dateTime(settings.nextRunAt)}</dd>
                  </div>
                </dl>
              ) : null}
              <div>
                <button
                  type="submit"
                  className="btn primary"
                  disabled={!canSave}
                >
                  {working === "saving" ? t("正在保存…") : t("保存设置")}
                </button>
              </div>
            </fieldset>
          </Form>
        ) : working === "loading" ? (
          <p role="status">{t("正在读取…")}</p>
        ) : null}
      </div>
    </section>
  );
}
