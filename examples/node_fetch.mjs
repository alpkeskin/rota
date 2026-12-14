// Rota with Node fetch: rotation, a country, and a sticky session.
// Needs: Node 20+, undici@8.14.1 (npm install undici@8.14.1)
// Run:   ROTA_USER=alice ROTA_PASS=secret node node_fetch.mjs
import { randomBytes } from "node:crypto"
import { fetch, ProxyAgent } from "undici"

const { ROTA_USER, ROTA_PASS } = process.env
if (!ROTA_USER || !ROTA_PASS) throw new Error("set ROTA_USER and ROTA_PASS")
const PROXY = process.env.ROTA_PROXY ?? "localhost:8000"
const ECHO = "https://api.ipify.org?format=json"

// The target rides in the username of the Proxy-Authorization header.
async function ip(target = "") {
  const token = "Basic " + Buffer.from(`${ROTA_USER}${target}:${ROTA_PASS}`).toString("base64")
  const dispatcher = new ProxyAgent({ uri: `http://${PROXY}`, token })
  try {
    const res = await fetch(ECHO, { dispatcher })
    return (await res.json()).ip
  } finally {
    await dispatcher.close()
  }
}

console.log("Rotation:", await ip(), await ip())
console.log("Country us:", await ip("-country-us"))
const session = "s" + randomBytes(4).toString("hex")
console.log(`Sticky session ${session}:`, await ip(`-session-${session}-ttl-10m`), await ip(`-session-${session}-ttl-10m`))
