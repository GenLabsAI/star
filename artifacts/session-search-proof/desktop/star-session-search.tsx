import { useCallback, useEffect, useMemo, useState, type ReactElement } from "react";
import { Text, View } from "react-native";
import { StyleSheet } from "react-native-unistyles";
import { AdaptiveModalSheet } from "@/components/adaptive-modal-sheet";
import { PressHighlight } from "@/components/ui/press-highlight";
import { getDesktopHost } from "@/desktop/host";
import type { StarSessionHit, StarSessionSearchResult, StarSessionTranscript } from "@/desktop/host";
import type { AggregatedAgent } from "@/hooks/use-aggregated-agents";
import { navigateToAgent } from "@/utils/navigate-to-agent";

/**
 * Past Star conversations imported into the app carry their Star session id
 * as a label, which is how a hit opens the thread the app already holds.
 */
const STAR_SESSION_LABEL = "star.session-id";
const MIN_QUERY_LENGTH = 3;
const SEARCH_DEBOUNCE_MS = 150;

type SearchState =
  | { status: "idle" }
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "ready"; result: StarSessionSearchResult };

/**
 * Asks Star's own database for sessions that match the words in their messages
 * or titles. The desktop main process runs the search; a browser build has no
 * bridge and shows nothing. The History search above only reads session titles,
 * so this is what finds "the session where we talked about the timeout".
 *
 * The first page is Star's own page: the app asks for the same eight matches
 * the terminal shows and offers the rest, so the two lists never disagree.
 */
function useStarSessionSearch(query: string): SearchState {
  const [state, setState] = useState<SearchState>({ status: "idle" });
  const canSearch = getDesktopHost()?.searchStarSessions !== undefined;

  useEffect(() => {
    if (!canSearch) return;
    const search = getDesktopHost()?.searchStarSessions;
    if (!search) return;
    const trimmed = query.trim();
    let cancelled = false;
    // Every state change runs after the timer, so typing does not set state
    // twice in one render and a short query settles instead of searching.
    const timer = setTimeout(
      () => {
        if (trimmed.length < MIN_QUERY_LENGTH) {
          setState({ status: "idle" });
          return;
        }
        setState({ status: "loading" });
        search({ query: trimmed, allProjects: true }).then(
          (result) => {
            if (cancelled) return;
            if (!result.ok) {
              setState({
                status: "error",
                message: result.message ?? "Star could not search its sessions.",
              });
              return;
            }
            setState({ status: "ready", result });
          },
          () => {
            if (!cancelled) {
              setState({ status: "error", message: "Star could not search its sessions." });
            }
          },
        );
      },
      trimmed.length < MIN_QUERY_LENGTH ? 0 : SEARCH_DEBOUNCE_MS,
    );
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [query, canSearch]);

  return canSearch ? state : { status: "idle" };
}

type TranscriptState =
  | { status: "loading" }
  | { status: "ready"; transcript: StarSessionTranscript }
  | { status: "error"; message: string };

/**
 * A Star session the app does not hold yet opens here, read-only: Star's own
 * database is the owner, and the terminal continues it.
 */
function StarSessionSheet({
  hit,
  onClose,
}: {
  hit: StarSessionHit | null;
  onClose: () => void;
}): ReactElement {
  const [state, setState] = useState<TranscriptState>({ status: "loading" });

  useEffect(() => {
    if (!hit) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      const read = getDesktopHost()?.readStarSession;
      if (!read) {
        setState({ status: "error", message: "Star sessions open from Star Desktop only." });
        return;
      }
      setState({ status: "loading" });
      read(hit.uuid).then(
        (transcript) => {
          if (cancelled) return;
          if (!transcript.ok) {
            setState({
              status: "error",
              message: transcript.message ?? "Star could not read that session.",
            });
            return;
          }
          setState({ status: "ready", transcript });
        },
        (error: unknown) => {
          if (!cancelled) setState({ status: "error", message: String(error) });
        },
      );
    }, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [hit]);

  const lines = state.status === "ready" ? (state.transcript.lines ?? []) : [];

  return (
    <AdaptiveModalSheet
      visible={hit !== null}
      onClose={onClose}
      header={{
        title: hit?.title || "Star session",
        subtitle: hit
          ? [hit.source === "cloud" ? "cloud · read-only" : "", hit.ago, hit.project]
              .filter(Boolean)
              .join(" · ")
          : undefined,
      }}
      scrollable
      testID="star-session-sheet"
    >
      <View style={styles.sheetBody}>
        {state.status === "loading" ? (
          <Text style={styles.sheetNote}>Reading the session…</Text>
        ) : null}
        {state.status === "error" ? <Text style={styles.sheetNote}>{state.message}</Text> : null}
        {state.status === "ready" && lines.length === 0 ? (
          <Text style={styles.sheetNote}>This session has no text to show.</Text>
        ) : null}
        {lines.map((line, index) => (
          <View key={`${index}-${line.role}`} style={styles.line}>
            <Text style={styles.lineRole}>{line.role}</Text>
            <Text style={styles.lineText}>{line.text}</Text>
          </View>
        ))}
      </View>
    </AdaptiveModalSheet>
  );
}

/**
 * Splits a snippet on the {{ }} marks Star puts around the words that matched,
 * so the app can draw them the way the terminal does. Text without marks comes
 * back as one plain piece.
 */
function splitMarks(snippet: string): Array<{ text: string; mark: boolean }> {
  const pieces: Array<{ text: string; mark: boolean }> = [];
  let rest = snippet;
  while (rest.length > 0) {
    const open = rest.indexOf("{{");
    const close = open === -1 ? -1 : rest.indexOf("}}", open + 2);
    if (open === -1 || close === -1) {
      pieces.push({ text: rest, mark: false });
      break;
    }
    if (open > 0) pieces.push({ text: rest.slice(0, open), mark: false });
    pieces.push({ text: rest.slice(open + 2, close), mark: true });
    rest = rest.slice(close + 2);
  }
  return pieces;
}

/**
 * One hit: which part of the session matched, the line around the match with
 * the matched words marked, then the session title and when it happened. The
 * same four things the terminal row shows, in the same order.
 */
function StarSessionHitRow({
  hit,
  onOpen,
}: {
  hit: StarSessionHit;
  onOpen: (hit: StarSessionHit) => void;
}): ReactElement {
  const handlePress = useCallback(() => onOpen(hit), [onOpen, hit]);
  const pieces = useMemo(() => splitMarks(hit.snippet), [hit.snippet]);
  const meta = [hit.source === "cloud" ? "cloud" : "", hit.project, hit.ago]
    .filter(Boolean)
    .join(" · ");

  return (
    <PressHighlight
      testID={`star-session-hit-${hit.uuid}`}
      onPress={handlePress}
      style={styles.row}
    >
      <View style={styles.rowBody}>
        <Text style={styles.rowPart}>{hit.partLabel}</Text>
        <Text style={styles.rowExcerpt} numberOfLines={2}>
          {pieces.map((piece, index) =>
            piece.mark ? (
              <Text key={index} style={styles.mark}>
                {piece.text}
              </Text>
            ) : (
              piece.text
            ),
          )}
        </Text>
      </View>
      <View style={styles.rowHeader}>
        <Text style={styles.rowTitle} numberOfLines={1}>
          {hit.title || "(untitled session)"}
        </Text>
        {meta.length > 0 ? <Text style={styles.rowTime}>{meta}</Text> : null}
      </View>
    </PressHighlight>
  );
}

/**
 * The Star half of the History search. Star ranks the matches and picks the
 * page; this draws it, says how many more there are, and says plainly when
 * nothing matches instead of padding the list with near-misses.
 */
export function StarSessionResults({
  query,
  agents,
}: {
  query: string;
  agents: AggregatedAgent[];
}): ReactElement | null {
  const state = useStarSessionSearch(query);
  const [sheetHit, setSheetHit] = useState<StarSessionHit | null>(null);

  const agentBySession = useMemo(() => {
    const bySession = new Map<string, AggregatedAgent>();
    for (const agent of agents) {
      const sessionId = agent.labels?.[STAR_SESSION_LABEL];
      if (sessionId) bySession.set(sessionId, agent);
    }
    return bySession;
  }, [agents]);

  const openHit = useCallback(
    (hit: StarSessionHit) => {
      const agent = agentBySession.get(hit.uuid);
      if (agent) {
        navigateToAgent({ serverId: agent.serverId, agentId: agent.id });
        return;
      }
      setSheetHit(hit);
    },
    [agentBySession],
  );

  const closeSheet = useCallback(() => setSheetHit(null), []);

  if (state.status === "idle" || state.status === "loading") {
    return null;
  }
  if (state.status === "error") {
    return (
      <View style={styles.notice} testID="star-session-search-error">
        <Text style={styles.noticeText}>{state.message}</Text>
      </View>
    );
  }

  const { result } = state;
  const cloudNote = result.cloud.status === "ok" ? "" : result.cloud.detail;

  if (result.allCommon) {
    return (
      <View style={styles.notice} testID="star-session-search-common-words">
        <Text style={styles.noticeText}>
          Every word in “{query.trim()}” is a common word, so nothing was searched. Add a word that
          carries meaning, like a name, a file or an error.
        </Text>
      </View>
    );
  }

  if (result.hits.length === 0) {
    return (
      <View style={styles.notice} testID="star-session-search-empty">
        <Text style={styles.noticeText}>
          No session matches that. Try fewer words, or a word you remember.
        </Text>
        {cloudNote.length > 0 ? <Text style={styles.noticeText}>{cloudNote}</Text> : null}
      </View>
    );
  }

  return (
    <>
      <View style={styles.results} testID="star-session-search-results">
        <View style={styles.headingRow}>
          <Text style={styles.heading}>In Star sessions</Text>
          <Text style={styles.heading}>
            {result.hits.length === 1 ? "1 match" : `${result.hits.length} matches`}
            {result.more > 0 ? ` · ${result.more} more` : ""}
          </Text>
        </View>
        {result.hits.map((hit) => (
          <StarSessionHitRow
            key={`${hit.uuid}-${hit.part}-${hit.snippet}`}
            hit={hit}
            onOpen={openHit}
          />
        ))}
        {result.more > 0 ? (
          <Text style={styles.noticeText}>
            {result.more} more in Star. Add a word to narrow the search.
          </Text>
        ) : null}
        {cloudNote.length > 0 ? <Text style={styles.noticeText}>{cloudNote}</Text> : null}
      </View>
      <StarSessionSheet hit={sheetHit} onClose={closeSheet} />
    </>
  );
}

const styles = StyleSheet.create((theme) => ({
  results: {
    paddingHorizontal: {
      xs: theme.spacing[3],
      md: theme.spacing[6],
    },
    paddingTop: theme.spacing[3],
    gap: theme.spacing[2],
  },
  headingRow: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: theme.spacing[2],
  },
  heading: {
    color: theme.colors.foregroundMuted,
    fontSize: theme.fontSize.sm,
  },
  row: {
    borderWidth: theme.borderWidth[1],
    borderColor: theme.colors.border,
    borderRadius: theme.borderRadius.lg,
    padding: theme.spacing[3],
    gap: theme.spacing[1],
  },
  rowHeader: {
    flexDirection: "row",
    alignItems: "center",
    gap: theme.spacing[2],
  },
  rowBody: {
    flexDirection: "row",
    alignItems: "flex-start",
    gap: theme.spacing[2],
  },
  rowPart: {
    color: theme.colors.foregroundMuted,
    fontSize: theme.fontSize.sm,
    minWidth: 90,
  },
  rowTitle: {
    flex: 1,
    color: theme.colors.foreground,
    fontSize: theme.fontSize.base,
  },
  rowTime: {
    color: theme.colors.foregroundMuted,
    fontSize: theme.fontSize.sm,
  },
  rowExcerpt: {
    flex: 1,
    color: theme.colors.foregroundMuted,
    fontSize: theme.fontSize.sm,
  },
  mark: {
    color: theme.colors.foreground,
    fontWeight: "600",
  },
  notice: {
    paddingHorizontal: {
      xs: theme.spacing[3],
      md: theme.spacing[6],
    },
    paddingTop: theme.spacing[3],
    gap: theme.spacing[1],
  },
  noticeText: {
    color: theme.colors.foregroundMuted,
    fontSize: theme.fontSize.sm,
  },
  sheetBody: {
    gap: theme.spacing[4],
    padding: theme.spacing[4],
  },
  sheetNote: {
    color: theme.colors.foregroundMuted,
    fontSize: theme.fontSize.base,
  },
  line: {
    gap: theme.spacing[1],
  },
  lineRole: {
    color: theme.colors.foregroundMuted,
    fontSize: theme.fontSize.sm,
  },
  lineText: {
    color: theme.colors.foreground,
    fontSize: theme.fontSize.base,
  },
}));
