/*
 * ideal_agent_fnc_preStart
 *
 * Runs once when the server process has started. Calling the extension makes
 * the game load the library, and the answer says whether it did: an extension
 * that is missing or could not be loaded answers with an empty string.
 */

private _version = "ideal_agent" callExtension "version";

if (_version isEqualTo "") then {
    diag_log text "[IDEAL] The agent extension did not load. Ideal will not hear from this server; see the Agent section of Ideal's README.";
} else {
    diag_log text format ["[IDEAL] Agent extension %1 loaded.", _version];
};
