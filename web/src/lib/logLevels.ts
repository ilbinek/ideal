export type LogLevel = "error" | "warning";

// What marks a line of an Arma RPT, a server's console output or Ideal's own log
// as worth a second look. Arma has no log levels, so this goes by wording. The
// lists are kept short on purpose: an RPT is full of harmless complaints, and a
// viewer that paints half of it red helps nobody.
const ERROR_PATTERNS: RegExp[] = [
  /Error in expression/i,
  /Error position:/i,
  /ErrorMessage:/i,
  /Exception code/i,
  /\bFatal\b/i,
  /Out of memory/i,
  /Unable to locate a running instance of Steam/i,
  /Application terminated/i,
  /Assertion failed/i,
  /Crash dump/i,
  // "Error" opening the message, after an optional clock time or [TAG].
  /^\s*(?:\d{1,4}[/.:-]\d{1,2}[/.:-]\d{1,4}[ ,T]+)?(?:\d{1,2}:\d{2}:\d{2}\s+)?(?:\[[^\]]+\]\s*)?Error\b/i,
  /\bError: /,
  /\bpanic: /,
];

const WARNING_PATTERNS: RegExp[] = [
  /Warning Message:/i,
  /\bWarning:/i,
  /\bWARNING\b/,
  /No entry '/,
  /Cannot (?:open|load|find|create)\b/i,
  /Missing addons/i,
  /\bUnable to\b/i,
  /\bfailed\b/i,
  /\bnot found\b/i,
];

/** Says whether a log line reports an error or a warning, or neither. */
export function classifyLine(line: string): LogLevel | null {
  if (line.length === 0) return null;
  for (const re of ERROR_PATTERNS) if (re.test(line)) return "error";
  for (const re of WARNING_PATTERNS) if (re.test(line)) return "warning";
  return null;
}
