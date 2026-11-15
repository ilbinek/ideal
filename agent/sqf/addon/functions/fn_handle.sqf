/*
 * ideal_agent_fnc_handle
 *
 * Carries out one command from Ideal and reports how it went:
 * ["result", [id, succeeded, value or reason]].
 *
 * Commands:
 *   ping                          proves that a round trip works
 *   resync                        Ideal has (re)connected and knows nothing: send the
 *                                 mission and the full list of who is connected now,
 *                                 not at the next half minute
 *   say [text]                    shows a line in the chat of everyone in the mission
 *   servercmd [password, command] runs a server command such as #kick or #lock, with
 *                                 the serverCommandPassword of the server's config
 *
 * After #shutdown the process ends, and the answer may never leave. Ideal
 * knows that and watches the process instead.
 */

params ["_id", "_name", "_args"];

private _result = switch (_name) do {
    case "ping": { [true, diag_tickTime] };
    case "resync": {
        ["mission", [missionName, worldName]] call ideal_agent_fnc_send;
        ((allUsers apply { getUserInfo _x }) select { count _x > 8 }) call ideal_agent_fnc_roster;
        [true, ""]
    };
    case "say": {
        _args params [["_text", "", [""]]];
        // -2: every client, not the server itself. What the server sends is
        // not subject to a mission's CfgRemoteExec restrictions.
        _text remoteExec ["systemChat", -2];
        [true, ""]
    };
    case "servercmd": {
        _args params [["_password", "", [""]], ["_command", "", [""]]];
        if (_password serverCommand _command) then { [true, ""] } else { [false, "refused"] };
    };
    default { [false, format ["This version of the add-on does not know the command '%1'.", _name]] };
};

["result", [_id, _result select 0, _result select 1]] call ideal_agent_fnc_send;
