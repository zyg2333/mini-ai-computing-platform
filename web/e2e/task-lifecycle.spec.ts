import { expect, test, type Locator } from "@playwright/test";
import type { components } from "../src/api/schema";

async function expectSlots(node: Locator, owners: (string | null)[]) {
  await expect(node.getByRole("listitem")).toHaveCount(owners.length);
  for (const [index, owner] of owners.entries()) {
    const name = `槽位 ${index}：${owner ?? "空闲"}`;
    const slot = node.getByRole(owner ? "button" : "listitem", {
      name,
      exact: true,
    });
    await expect(slot).toBeVisible();
    if (owner) await expect(slot).toHaveText(owner);
  }
}

test("完成 A 后自动放行排队的 C，申请 0 个 GPU 时保留原任务", async ({
  page,
}) => {
  await page.goto(`http://${process.env.PLATFORM_ADDR}/`);
  const table = page.getByRole("table");
  const rows = table.getByRole("row").filter({ has: page.getByRole("cell") });
  const gpus = page.getByLabel("申请 GPU 数");
  const nodeA = page.getByRole("article", { name: /^node-a ·/ });
  const nodeB = page.getByRole("article", { name: /^node-b ·/ });
  const free = page
    .getByRole("region", { name: "概览" })
    .locator('dt:visible:text-is("全局空闲") + dd:visible');

  async function submit(name: string, count: number) {
    await page.getByLabel("名称", { exact: true }).fill(name);
    await gpus.fill(String(count));
    await page.getByRole("button", { name: "提交", exact: true }).click();
  }

  // 保留首次出现的短 ID，核对后续任务行和槽位指向同一项任务。
  async function taskLabel(name: string) {
    return table
      .getByRole("button", { name: new RegExp(`^${name} · [0-9a-f]{8}$`) })
      .innerText();
  }

  function taskRow(label: string) {
    return rows.filter({
      has: page.getByRole("button", { name: label, exact: true }),
    });
  }

  async function expectTask(
    label: string,
    status: components["schemas"]["TaskStatus"],
    locationOrReason: string,
  ) {
    const row = taskRow(label);
    await expect(
      row.getByRole("cell", { name: status, exact: true }),
    ).toBeVisible();
    await expect(
      row.getByRole("cell", { name: locationOrReason, exact: true }),
    ).toBeVisible();
  }

  async function expectFullyOccupied(a: string, b: string) {
    await expectTask(a, "RUNNING", "node-a 槽位 0–3");
    await expectTask(b, "RUNNING", "node-b 槽位 0–1");
    await expectSlots(nodeA, [a, a, a, a]);
    await expectSlots(nodeB, [b, b]);
    await expect(free).toHaveText("0");
  }

  await submit("A", 4);
  const a = await taskLabel("A");
  await expect(rows).toHaveCount(1);
  await expectTask(a, "RUNNING", "node-a 槽位 0–3");
  await expectSlots(nodeA, [a, a, a, a]);
  await expectSlots(nodeB, [null, null]);
  await expect(free).toHaveText("2");

  await submit("B", 2);
  const b = await taskLabel("B");
  await expect(rows).toHaveCount(2);
  await expectFullyOccupied(a, b);

  await submit("C", 1);
  const reason = "总量不足，全局空闲 0 个";
  await expect(
    page.getByText(`已排队：${reason}`, { exact: true }),
  ).toBeVisible();
  const c = await taskLabel("C");
  await expect(rows).toHaveCount(3);
  await expectTask(c, "QUEUED", reason);
  await expectFullyOccupied(a, b);

  await taskRow(a).getByRole("button", { name: "完成", exact: true }).click();
  await expect(rows).toHaveCount(3);
  await expectTask(a, "COMPLETED", "—");
  await expectTask(b, "RUNNING", "node-b 槽位 0–1");
  await expectTask(c, "RUNNING", "node-a 槽位 0");
  await expectSlots(nodeA, [c, null, null, null]);
  await expectSlots(nodeB, [b, b]);
  await expect(free).toHaveText("3");

  const before = await rows.allInnerTexts();
  await expect(gpus).toHaveAccessibleDescription("");
  await submit("D", 0);
  await expect(gpus).toHaveAccessibleDescription(/\S/);
  const errorId = await gpus.getAttribute("aria-describedby");
  const error = page.locator(`[id="${errorId}"]`);
  await expect(error).toBeVisible();
  await expect(error).toHaveText(/\S/, { useInnerText: true });
  // 提交反馈收起时页面会滚动，每次都比较同一时刻的相对位置。
  await expect
    .poll(async () => {
      const [field, message] = await Promise.all([
        gpus.boundingBox(),
        error.boundingBox(),
      ]);
      return field && message && message.y - (field.y + field.height);
    })
    .toBeGreaterThanOrEqual(0);
  expect(await rows.allInnerTexts()).toEqual(before);
});
