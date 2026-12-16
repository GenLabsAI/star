import { execFile } from "node:child_process";

import { starBinary } from "./star-cloud.js";

/**
 * One hit from `star session search --json`, mapped to the words the app uses.
 * The fields come from Star's shared result shape, so a hit reads the same here
 * as it does in the terminal: the same ranking, the same labels, the same line.
 */
export interface StarSessionHit {
  /** Short session hash, as the terminal prints it. */
  id: string;
  /** The full Star session id, for opening the session. */
  uuid: string;
  title: string;
  /** Local time, formatted by Star, e.g. "2026-12-12 23:40". */
  time: string;
  /** How long ago it was, in Star's own words: "2h ago". */
  ago: string;
  kind: string;
  source: string;
  /** Which part of the session matched: message, answer, command, output. */
  part: string;
  /** The same part, ready to show: "your message", "agent answer". */
  partLabel: string;
  role?: string;
  /** The project the session belongs to, when the search crossed projects. */
  project?: string;
  excerpt: string;
  /** The line around the match; matched words sit between {{ and }}. */
  snippet: string;
  score: number;
}

/** What the cloud half of the search did; "unavailable" means it did not run. */
export interface StarSessionCloud {
  status: string;
  detail: string;
  route?: string;
}

export interface StarSessionSearchResult {
  ok: boolean;
  hits: StarSessionHit[];
  /** Distinct sessions the hits come from. */
  sessions: number;
  /** Every good match; hits is the page Star chose to show. */
  total: number;
  /** How many further matches there are. */
  more: number;
  /** Every word was a common word, so nothing was searched. */
  allCommon: boolean;
  cloud: StarSessionCloud;
  message?: string;
}

export interface StarSessionTranscriptLine {
  role: string;
  text: string;
}

export interface StarSessionTranscript {
  ok: boolean;
  title?: string;
  time?: string;
  lines?: StarSessionTranscriptLine[];
  message?: string;
}

interface RunResult {
  ok: boolean;
  stdout: string;
  stderr: string;
}

/** The shape Star writes, before it is mapped to the app's names. */
interface RawHit {
  id?: string;
  uuid?: string;
  title?: string;
  time?: string;
  ago?: string;
  kind?: string;
  source?: string;
  part?: string;
  part_label?: string;
  role?: string;
  project?: string;
  excerpt?: string;
  snippet?: string;
  score?: number;
}

interface RawResult {
  hits?: RawHit[];
  sessions?: number;
  total?: number;
  more?: number;
  all_common?: boolean;
  cloud?: { status?: string; detail?: string; route?: string };
}

/** An empty, honest result: nothing was searched and nothing matched. */
function emptyResult(): StarSessionSearchResult {
  return {
    ok: true,
    hits: [],
    sessions: 0,
    total: 0,
    more: 0,
    allCommon: false,
    cloud: { status: "unavailable", detail: "" },
  };
}

function toHit(raw: RawHit): StarSessionHit {
  return {
    id: raw.id ?? "",
    uuid: raw.uuid ?? "",
    title: raw.title ?? "",
    time: raw.time ?? "",
    ago: raw.ago ?? "",
    kind: raw.kind ?? "",
    source: raw.source ?? "",
    part: raw.part ?? "",
    partLabel: raw.part_label ?? "",
    role: raw.role,
    project: raw.project,
    excerpt: raw.excerpt ?? "",
    snippet: raw.snippet ?? "",
    score: typeof raw.score === "number" ? raw.score : 0,
  };
}

/**
 * Runs the installed Star CLI and collects its output. The renderer never
 * spawns a process; only the desktop main process can find the binary.
 */
function runStar(args: string[], timeoutMs: number): Promise<RunResult> {
  return new Promise((resolve) => {
    execFile(
      starBinary(),
      args,
      { timeout: timeoutMs, windowsHide: true, maxBuffer: 16 * 1024 * 1024 },
      (error, stdout, stderr) => {
        resolve({
          ok: !error,
          stdout: stdout ?? "",
          stderr: (stderr ?? "") + (error && !stderr ? error.message : ""),
        });
      },
    );
  });
}

/**
 * Searches Star's own sessions: message text and titles, across every project
 * on this machine, and the signed-in account's cloud sessions, in one list.
 * The ranking, the page size and the labels are Star's, not the app's, so this
 * list matches what the terminal shows for the same words. Star Desktop asks
 * for more than the terminal's short first page, so a search does not stop at
 * eight rows in the app. A failure carries Star's own line, so the app shows
 * the reason instead of an empty list that looks like no match.
 */
export async function searchStarSessions(input: {
  query: string;
  allProjects?: boolean;
}): Promise<StarSessionSearchResult> {
  const query = input.query.trim();
  if (query.length === 0) {
    return emptyResult();
  }
  	const args = ["session", "search", query, "--json"];
	if (input.allProjects) {
		args.push("--all");
	}
	// The terminal shows eight rows by default; the app's scrollable list can
	// hold a longer page, so ask for it instead of hiding the rest.
	args.push("--limit", "50");
  const run = await runStar(args, 20_000);
  if (!run.ok) {
    const message = (run.stderr || run.stdout).trim();
    return {
      ...emptyResult(),
      ok: false,
      message: message || "Star could not search its sessions.",
    };
  }
  try {
    const parsed = JSON.parse(run.stdout) as RawResult;
    return {
      ok: true,
      hits: Array.isArray(parsed.hits) ? parsed.hits.map(toHit) : [],
      sessions: parsed.sessions ?? 0,
      total: parsed.total ?? 0,
      more: parsed.more ?? 0,
      allCommon: parsed.all_common === true,
      cloud: {
        status: parsed.cloud?.status ?? "unavailable",
        detail: parsed.cloud?.detail ?? "",
        route: parsed.cloud?.route,
      },
    };
  } catch {
    return { ...emptyResult(), ok: false, message: "Star returned unreadable search results." };
  }
}

/**
 * Reads one Star session's transcript, read-only, for a session the app does
 * not hold as a thread. A local session is read from Star's database and a
 * cloud hit is read from its cloud thread; Star's own command picks the one
 * that holds the id. Opening it here never continues it.
 */
export async function readStarSession(sessionId: string): Promise<StarSessionTranscript> {
  if (sessionId.trim().length === 0) {
    return { ok: false, message: "Star returned no session." };
  }
  const run = await runStar(["session", "show", sessionId, "--json"], 20_000);
  if (!run.ok) {
    const message = (run.stderr || run.stdout).trim();
    return { ok: false, message: message || "Star could not read that session." };
  }
  try {
    const parsed = JSON.parse(run.stdout) as {
      meta?: { title?: string; created?: string };
      messages?: Array<{
        role?: string;
        parts?: Array<{ type?: string; text?: string }>;
      }>;
    };
    const lines: StarSessionTranscriptLine[] = [];
    for (const message of parsed.messages ?? []) {
      const text = (message.parts ?? [])
        .filter((part) => part.type === "text" && typeof part.text === "string")
        .map((part) => part.text)
        .join("\n")
        .trim();
      if (text.length === 0) {
        continue;
      }
      lines.push({ role: message.role ?? "message", text });
    }
    return {
      ok: true,
      title: parsed.meta?.title ?? "",
      time: parsed.meta?.created ?? "",
      lines,
    };
  } catch {
    return { ok: false, message: "Star returned an unreadable session." };
  }
}
