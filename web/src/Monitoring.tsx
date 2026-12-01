import { Fragment, useEffect, useRef, useState } from "react";
import {
  Alert,
  Badge,
  Button,
  EmptyState,
  Loading,
  Select,
  TextField,
} from "@fastrd/ui-react";
import { ChevronDown, RefreshCw, X } from "lucide-react";
import { Icon } from "./Icon";

type Metrics = {
  duration_seconds: number;
  papers_read: number;
  edits_count: number;
  ai_runs: number;
  exports_count: number;
  total_events: number;
};
type Module = Metrics & { module: string };
type App = Metrics & {
  custom_metrics?: Record<string, number>;
  client_id: string;
  name: string;
  active_users: number;
  last_sync_at: string | null;
  modules: Module[];
};
type Day = Metrics & { day: string; active_users: number };
type User = Metrics & {
  custom_metrics?: Record<string, number>;
  subject: string;
  name: string;
  email: string;
  active_apps: number;
  last_active_at: string | null;
};
type Event = {
  id: string;
  client_id: string;
  app_name: string;
  subject: string;
  name: string;
  module: string;
  metric_type: string;
  value: number;
  unit: string;
  occurred_at: string;
  received_at: string;
  event_count?: number;
};
type Overview = {
  range: string;
  summary: {
    custom_metrics?: Record<string, number>;
    active_users: number;
    total_duration_seconds: number;
    total_papers_read: number;
    total_edits: number;
    total_ai_runs: number;
    total_exports: number;
    total_events: number;
  };
  by_app: App[];
  daily_series: Day[];
  top_users: User[];
  recent_events: Event[];
};
type Detail = Overview & { user: User; custom_metrics?: Record<string, number> };
const number = (n: number) => n.toLocaleString("zh-CN");
function duration(n: number) {
  return n < 60
    ? `${number(n)}s`
    : `${Math.floor(n / 3600)}h ${Math.floor((n % 3600) / 60)}m`;
}
const timestamp = (s: string | null) =>
  s ? new Date(s).toLocaleString("zh-CN") : "尚未同步";
const labels: Record<string, string> = {
  active_seconds: "使用时长",
  papers_read: "论文阅读",
  edits_count: "编辑",
  ai_runs: "AI 运行",
  exports_count: "导出",
  documents_created: "新建文档",
  comments_count: "评论",
  latex_compiles: "LaTeX 编译",
  figure_nodes_saved: "图件组件保存",
  slides_edited: "幻灯片编辑",
  preview_starts: "预览启动",
  checkpoints_created: "版本快照",
  components_reused: "组件复用",
  annotations_created: "批注高亮",
  reading_minutes: "精读分钟",
  notes_synced: "笔记同步",
  articles_read: "资讯阅读",
  digests_generated: "简报生成",
  bookmarks_saved: "收藏条目",
  app_launches: "应用启动",
  workflow_updates: "工作流更新",
  shares_created: "创建分享",
};
const trends = {
  duration_seconds: "使用时长",
  papers_read: "论文阅读量",
  edits_count: "编辑量",
  active_users: "活跃用户",
};
type Trend = keyof typeof trends;

function TrendChart({ days }: { days: Day[] }) {
  const [metric, setMetric] = useState<Trend>("duration_seconds");
  const [selected, setSelected] = useState<number | null>(null);
  const container = useRef<HTMLDivElement>(null);
  const [chartWidth, setChartWidth] = useState(960);
  useEffect(() => {
    if (!container.current) return;
    const observer = new ResizeObserver(([entry]) =>
      setChartWidth(Math.max(280, Math.min(960, entry.contentRect.width))),
    );
    observer.observe(container.current);
    return () => observer.disconnect();
  }, []);
  const max = Math.max(1, ...days.map((day) => day[metric]));
  const step = (chartWidth - 120) / Math.max(1, days.length);
  const format = (n: number) =>
    metric === "duration_seconds" ? duration(n) : number(n);
  return (
    <div className="monitoring-trend" ref={container}>
      <div className="section-heading">
        <h3>每日趋势</h3>
        <div className="monitoring-switch" aria-label="趋势指标">
          {Object.entries(trends).map(([key, label]) => (
            <Button
              key={key}
              aria-pressed={metric === key}
              onClick={() => setMetric(key as Trend)}
            >
              {label}
            </Button>
          ))}
        </div>
      </div>
      <p className="monitoring-tooltip" aria-live="polite">
        {selected !== null && days[selected]
          ? `${days[selected].day} · ${trends[metric]} ${format(days[selected][metric])}`
          : "将鼠标移至柱形或使用 Tab 查看每天的数据 · UTC 日期"}
      </p>
      <svg
        className="monitoring-chart"
        viewBox={`0 0 ${chartWidth} 260`}
        role="group"
        aria-label={`${trends[metric]}每日趋势`}
      >
        {[0, 0.5, 1].map((ratio) => (
          <g key={ratio}>
            <line
              x1="100"
              x2={chartWidth - 20}
              y1={210 - ratio * 180}
              y2={210 - ratio * 180}
              className="monitoring-gridline"
            />
            <text x="90" y={215 - ratio * 180} textAnchor="end">
              {format(Math.round(max * ratio))}
            </text>
          </g>
        ))}
        {days.map((day, i) => {
          const height = (day[metric] / max) * 180;
          return (
            <g
              key={day.day}
              tabIndex={0}
              role="img"
              aria-label={`${day.day}: ${format(day[metric])}`}
              onFocus={() => setSelected(i)}
              onBlur={() => setSelected(null)}
              onMouseEnter={() => setSelected(i)}
              onMouseLeave={() => setSelected(null)}
            >
              <rect
                className="monitoring-chart-hit"
                x={100 + i * step}
                y="25"
                width={step}
                height="185"
              />
              <rect
                className="monitoring-bar"
                x={100 + i * step + step * 0.15}
                y={210 - height}
                width={step * 0.7}
                height={height}
                rx="2"
              >
                <title>
                  {day.day}: {format(day[metric])}
                </title>
              </rect>
              {(i === 0 ||
                i === days.length - 1 ||
                i % Math.ceil(days.length / (chartWidth < 500 ? 3 : 6)) ===
                  0) && (
                <text x={100 + (i + 0.5) * step} y="240" textAnchor="middle">
                  {day.day.slice(5)}
                </text>
              )}
            </g>
          );
        })}
      </svg>
    </div>
  );
}
function Projects({ apps }: { apps: App[] }) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  return (
    <div className="monitoring-table-wrap">
      <table className="monitoring-table">
        <caption>项目活动与模块分布</caption>
        <thead>
          <tr>
            {[
              "项目",
              "活跃用户",
              "使用时长",
              "论文",
              "编辑",
              "AI 运行",
              "导出",
              "最近同步",
            ].map((label) => (
              <th key={label} scope="col">
                {label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {apps.map((app) => (
            <Fragment key={app.client_id}>
              <tr>
                <th scope="row">
                  <strong>{app.name}</strong>
                  <small>{app.client_id}</small>
                  <Button
                    aria-expanded={!!expanded[app.client_id]}
                    onClick={() =>
                      setExpanded((old) => ({
                        ...old,
                        [app.client_id]: !old[app.client_id],
                      }))
                    }
                  >
                    <Icon icon={ChevronDown} />
                    模块分布
                  </Button>
                </th>
                <td>{number(app.active_users)}</td>
                <td>{duration(app.duration_seconds)}</td>
                <td>{number(app.papers_read)}</td>
                <td>{number(app.edits_count)}</td>
                <td>{number(app.ai_runs)}</td>
                <td>{number(app.exports_count)}</td>
                <td>{timestamp(app.last_sync_at)}</td>
              </tr>
              {expanded[app.client_id] && (
                <tr className="monitoring-modules">
                  <td colSpan={8}>
                    {!!Object.keys(app.custom_metrics ?? {}).length && (
                      <div className="monitoring-custom-metrics" aria-label="项目专属事件">
                        <strong>项目专属事件</strong>
                        {Object.entries(app.custom_metrics ?? {})
                          .sort(([a], [b]) => a.localeCompare(b))
                          .map(([key, value]) => (
                            <Badge key={key}>
                              {Object.hasOwn(labels, key) ? labels[key] : key} · {number(value)}
                            </Badge>
                          ))}
                      </div>
                    )}
                    {app.modules.length ? (
                      <ul>
                        {app.modules.map((module) => (
                          <li key={module.module}>
                            <Badge>{module.module}</Badge>
                            <span>
                              时长 {duration(module.duration_seconds)}
                            </span>
                            <span>编辑 {number(module.edits_count)}</span>
                            <span>论文 {number(module.papers_read)}</span>
                            <span>AI {number(module.ai_runs)}</span>
                            <span>导出 {number(module.exports_count)}</span>
                          </li>
                        ))}
                      </ul>
                    ) : (
                      <EmptyState title="暂无模块活动" />
                    )}
                  </td>
                </tr>
              )}
            </Fragment>
          ))}
        </tbody>
      </table>
      {!apps.length && <EmptyState title="暂无项目" />}
    </div>
  );
}
function Feed({ events }: { events: Event[] }) {
  return events.length ? (
    <ul className="monitoring-feed">
      {events.map((event) => (
        <li key={event.id}>
          <time
            dateTime={event.occurred_at}
            title={`同步于 ${timestamp(event.received_at)}`}
          >
            {timestamp(event.occurred_at)}
          </time>
          <Badge tone="info">{event.app_name}</Badge>
          <strong>{event.name || event.subject}</strong>
          <span>{event.module}</span>
          <span>{labels[event.metric_type] || event.metric_type}{typeof event.event_count === "number" && event.event_count > 1 && ` · ${number(event.event_count)} 次`}</span>
          <b>
            {event.unit === "seconds"
              ? duration(event.value)
              : `${number(event.value)}${event.unit === "bytes" ? " B" : ""}`}
          </b>
        </li>
      ))}
    </ul>
  ) : (
    <EmptyState title="暂无同步活动" />
  );
}

export function Monitoring({ api }: { api: <T>(path: string) => Promise<T> }) {
  const [range, setRange] = useState("30d"),
    [client, setClient] = useState(""),
    [search, setSearch] = useState("");
  const [data, setData] = useState<Overview>(),
    [apps, setApps] = useState<{ id: string; name: string }[]>([]);
  const [detail, setDetail] = useState<Detail>(),
    [selectedUser, setSelectedUser] = useState("");
  const [loading, setLoading] = useState(false),
    [detailLoading, setDetailLoading] = useState(false),
    [error, setError] = useState("");
  const generation = useRef(0),
    detailGeneration = useRef(0);
  async function load() {
    const request = ++generation.current;
    ++detailGeneration.current;
    setDetail(undefined);
    setSelectedUser("");
    setDetailLoading(false);
    setLoading(true);
    setError("");
    try {
      const query = new URLSearchParams({
        range,
        client_id: client,
        q: search.trim(),
      });
      const result = await api<Overview>("/admin/monitoring/overview?" + query);
      if (generation.current !== request) return;
      setData(result);
      // The unfiltered app catalog includes projects with no reported activity.
      if (!client)
        setApps(
          result.by_app.map((app) => ({ id: app.client_id, name: app.name })),
        );
    } catch (cause) {
      if (generation.current === request)
        setError(cause instanceof Error ? cause.message : "读取监控数据失败");
    } finally {
      if (generation.current === request) setLoading(false);
    }
  }
  async function inspect(subject: string) {
    const request = ++detailGeneration.current;
    setSelectedUser(subject);
    setDetail(undefined);
    setDetailLoading(true);
    setError("");
    try {
      const result = await api<Detail>(
        `/admin/monitoring/users/${encodeURIComponent(subject)}?range=${data?.range || range}`,
      );
      if (detailGeneration.current === request) setDetail(result);
    } catch (cause) {
      if (detailGeneration.current === request)
        setError(cause instanceof Error ? cause.message : "读取用户活动失败");
    } finally {
      if (detailGeneration.current === request) setDetailLoading(false);
    }
  }
  useEffect(() => {
    void load();
    return () => {
      ++generation.current;
      ++detailGeneration.current;
    };
  }, []);
  const summary = data?.summary;
  return (
    <section className="monitoring">
      <div className="section-heading">
        <div>
          <h2>监控面板</h2>
          <p>跨项目使用情况与同步活动 · 按 UTC 日期汇总</p>
        </div>
        <Badge tone="info">管理员</Badge>
      </div>
      <form
        className="monitoring-filters"
        onSubmit={(event) => {
          event.preventDefault();
          void load();
        }}
      >
        <label>
          时间范围
          <Select
            aria-label="时间范围"
            value={range}
            onChange={(event) => setRange(event.target.value)}
          >
            {["7d", "30d", "90d"].map((value) => (
              <option key={value} value={value}>
                近 {value.slice(0, -1)} 天
              </option>
            ))}
          </Select>
        </label>
        <label>
          项目
          <Select
            aria-label="项目"
            value={client}
            onChange={(event) => setClient(event.target.value)}
          >
            <option value="">全部项目</option>
            {apps.map((app) => (
              <option key={app.id} value={app.id}>
                {app.name}
              </option>
            ))}
          </Select>
        </label>
        <label>
          用户搜索
          <TextField
            aria-label="用户搜索"
            value={search}
            maxLength={200}
            placeholder="姓名、邮箱或用户 ID"
            onChange={(event) => setSearch(event.target.value)}
          />
        </label>
        <Button type="submit" disabled={loading}>
          <Icon icon={RefreshCw} />
          刷新
        </Button>
      </form>
      {error && <Alert tone="danger">{error}</Alert>}
      {loading && <Loading label="正在读取监控数据…" />}
      {data && summary && (
        <div aria-busy={loading}>
          <div className="monitoring-kpis">
            {[
              ["活跃用户", number(summary.active_users)],
              ["使用时长", duration(summary.total_duration_seconds)],
              ["论文阅读量", number(summary.total_papers_read)],
              ["编辑量", number(summary.total_edits)],
              ["AI 运行量", number(summary.total_ai_runs)],
              [
                "导出与同步事件数",
                `${number(summary.total_exports)} / ${number(summary.total_events)}`,
              ],
            ].map(([label, value]) => (
              <div className="monitoring-kpi" key={label}>
                <span>{label}</span>
                <strong>{value}</strong>
              </div>
            ))}
          </div>
          {!summary.total_events && (
            <EmptyState title="所选范围内暂无活动">
              <p>项目通过 SDK 同步活动后，数据将显示在这里。</p>
            </EmptyState>
          )}
          <TrendChart days={data.daily_series} />
          <h3>项目分布</h3>
          <Projects apps={data.by_app} />
          <h3>
            用户活跃排行 <small>按使用时长排序 · 最多 50 人</small>
          </h3>
          {data.top_users.length ? (
            <div className="monitoring-table-wrap">
              <table className="monitoring-table">
                <thead>
                  <tr>
                    <th>用户</th>
                    <th>项目数</th>
                    <th>使用时长</th>
                    <th>论文</th>
                    <th>编辑</th>
                    <th>AI 运行</th>
                    <th>导出</th>
                    <th>最近活跃</th>
                  </tr>
                </thead>
                <tbody>
                  {data.top_users.map((user) => (
                    <tr key={user.subject}>
                      <th scope="row">
                        <Button
                          aria-pressed={selectedUser === user.subject}
                          onClick={() => void inspect(user.subject)}
                        >
                          {user.name || user.subject}
                        </Button>
                        <small>{user.email}</small>
                      </th>
                      <td>{user.active_apps}</td>
                      <td>{duration(user.duration_seconds)}</td>
                      <td>{number(user.papers_read)}</td>
                      <td>{number(user.edits_count)}</td>
                      <td>{number(user.ai_runs)}</td>
                      <td>{number(user.exports_count)}</td>
                      <td>{timestamp(user.last_active_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <EmptyState title="暂无活跃用户" />
          )}
          {(detailLoading || detail) && (
            <section className="monitoring-detail" aria-label="用户活动详情">
              <div className="section-heading">
                <h3>
                  {detail
                    ? `${detail.user.name || detail.user.subject} · 跨项目活动`
                    : "用户活动详情"}
                </h3>
                <Button
                  aria-label="关闭用户详情"
                  onClick={() => {
                    ++detailGeneration.current;
                    setDetail(undefined);
                    setDetailLoading(false);
                    setSelectedUser("");
                  }}
                >
                  <Icon icon={X} />
                </Button>
              </div>
              {detailLoading ? (
                <Loading label="正在读取用户活动…" />
              ) : (
                detail && (
                  <>
                    <p>
                      {detail.user.email} · {detail.user.active_apps} 个活跃项目
                      · {duration(detail.user.duration_seconds)}
                    </p>
                    <Projects
                      apps={detail.by_app.filter((app) => app.total_events > 0)}
                    />
                    <TrendChart days={detail.daily_series} />
                    <h3>用户最近活动</h3>
                    <Feed events={detail.recent_events} />
                  </>
                )
              )}
            </section>
          )}
          <h3>
            最近同步活动 <small>按发生时间排序 · 最多 50 条</small>
          </h3>
          <Feed events={data.recent_events} />
        </div>
      )}
    </section>
  );
}
