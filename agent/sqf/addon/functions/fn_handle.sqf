/*
 * ideal_agent_fnc_handle
 *
 * Carries out one command from Ideal and reports how it went:
 * ["result", [id, succeeded, value or reason]].
 *
 * Commands so far:
 *   ping     proves that a round trip works
 *   resync   Ideal has (re)connected and knows nothing: send the mission and
 *            the full list of who is connected now, not at the next half minute
 */

params ["_id", "_name", "_args"];

private _result = switch (_name) do {
    case "ping": { [true, diag_tickTime] };
    case "resync": {
        ["mission", [missionName, worldName]] call ideal_agent_fnc_send;
        ((allUsers apply { getUserInfo _x }) select { count _x > 8 }) call ideal_agent_fnc_roster;
        [true, ""]
    };
    default { [false, format ["This version of the add-on does not know the command '%1'.", _name]] };
};

["result", [_id, _result select 0, _result select 1]] call ideal_agent_fnc_send;
