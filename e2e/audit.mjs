import { chromium } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
if (!process.env.YWHA_TEST_CDP) throw new Error("YWHA_TEST_CDP must point to the shared Chromium");
const client = await chromium.connectOverCDP(process.env.YWHA_TEST_CDP);
try {
  const context = client.contexts()[0];
  const expected = process.env.YWHA_TEST_PAGE;
  const page = context.pages().find((tab) => !expected || tab.url().startsWith(expected));
  if (!page) throw new Error("Open the requested YWHA screen in Preview first");
  const result = await new AxeBuilder({ page }).withTags(["wcag2a","wcag2aa","wcag21a","wcag21aa"]).analyze();
  console.log(JSON.stringify({ path: new URL(result.url).pathname, language: await page.locator("html").getAttribute("lang"), violations: result.violations.map(({id,impact,nodes}) => ({id,impact,targets:nodes.map(n => n.target)})) }));
  if (result.violations.length) process.exitCode = 1;
} finally {
  await client.close();
}
