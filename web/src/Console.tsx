import { Card, Empty } from "antd";
import { useId } from "react";
import type { ApiClient } from "./api/client";
import { SystemSettings } from "./features/system/SystemSettings";
import { SystemStatus } from "./features/system/SystemStatus";

// 概览的数字来自节点占用和任务列表，接入前显示为“—”。
const overview = ["总容量", "全局空闲", "单节点最多空闲", "运行", "排队"];

export function Console({ api }: { api: ApiClient }) {
  return (
    <>
      <header className="top-bar">
        <div className="top-bar-inner">
          <h1 className="brand">
            <img src="/platform.svg" alt="" width="28" height="28" />
            Mini AI Computing Platform
          </h1>
          <SystemStatus api={api} />
          <SystemSettings api={api} />
        </div>
      </header>
      <main className="console">
        <section className="overview" aria-label="概览">
          <dl>
            {overview.map((label) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>—</dd>
              </div>
            ))}
          </dl>
        </section>
        <Placeholder title="节点占用" />
        <Placeholder title="提交任务" />
        <Placeholder title="任务" />
      </main>
    </>
  );
}

// 后续的票用对应的业务组件替换占位区块。
function Placeholder({ title }: { title: string }) {
  const id = useId();
  return (
    <section aria-labelledby={id}>
      <Card title={<h2 id={id}>{title}</h2>}>
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={false} />
      </Card>
    </section>
  );
}
