import { visibilityMarker, threadVisibility } from "/tmp/paseo-check/packages/app/src/teams/star-teams.ts";
console.log("Star Desktop: team tag probe (GenLabsAI/star#105 display fix)");
console.log("Uses the patched packages/app/src/teams/star-teams.ts helpers.");
console.log("");
for (const [label, snapshot, teamId] of [
  ["Your thread (non-team, no visibility)", { thread: { id: "t1", title: "Fix build" }, role: "owner" }, "yours"],
  ["Shared with you (non-team, no visibility)", { thread: { id: "t2", title: "Review notes" }, role: "prompt" }, "shared"],
  ["Team thread, team-public", { thread: { id: "t3", title: "Ship login fix", visibility: "team-public" }, team_name: "Acme", role: "member" }, "team-1"],
  ["Team thread, private", { thread: { id: "t4", title: "Private notes", visibility: "private" }, team_name: "Acme", role: "prompt" }, "team-1"],
]) {
  const access = { team: snapshot.team_name ?? "" };
  const marker = visibilityMarker(threadVisibility(snapshot)) || (access.team ? "[team-public]" : "");
  const fallbackTeam = teamId === "shared" ? "Shared with you" : teamId === "yours" ? "Your thread" : teamId;
  const teamName = access.team || fallbackTeam;
  console.log(`Case: ${label}`);
  console.log(`  TeamThreadScreen header: ${teamName}${marker ? "  " + marker : "  (no tag)"}`);
  console.log(`  Marker: ${JSON.stringify(marker)}`);
  console.log("");
}
// TeamsScreen list row rule from patches/0022.
for (const [label, section, thread] of [
  ["Your threads row (non-team)", "yours", { id: "t1", title: "Fix build" }],
  ["Shared row (non-team)", "shared", { id: "t2", title: "Review notes" }],
  ["Team threads row", "team", { id: "t3", title: "Ship login fix", visibility: "team-public" }],
]) {
  const isTeamThread = section === "team" || Boolean(thread.team_id || thread.team_name || thread.visibility);
  const markerText = isTeamThread ? visibilityMarker(thread.visibility) || "[team-public]" : "";
  const marker = markerText ? `${markerText} ` : "";
  console.log(`Case: ${label}`);
  console.log(`  TeamsScreen row: ${marker}${thread.title}`);
  console.log(`  Marker: ${JSON.stringify(marker)}`);
  console.log("");
}
