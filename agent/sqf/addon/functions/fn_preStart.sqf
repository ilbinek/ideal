/*
 * ideal_agent_fnc_preStart
 *
 * Runs once when the server process has started. Calling the extension makes
 * the game load the library, and the answer says whether it did: an extension
 * that is missing or could not be loaded answers with an empty string.
 *
 * The first report is what makes the extension connect to Ideal, so Ideal
 * knows the process is up before any mission runs.
 */

private _version = "ideal_agent" callExtension "version";

if (_version isEqualTo "") exitWith {
    diag_log text "[IDEAL] The agent extension did not load. Ideal will not hear from this server; see the server add-on section of Ideal's README.";
};

diag_log text format ["[IDEAL] Agent extension %1 loaded.", _version];

"ideal_agent" callExtension ["up", ["boot", [
    productVersion select 2,
    productVersion select 3,
    productVersion select 6,
    productVersion select 7
]]];
