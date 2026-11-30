export const dynamic = "force-dynamic";
export default function Page() {
  return <main><h1>Faro · Next.js SSR</h1><time>{new Date().toISOString()}</time></main>;
}
