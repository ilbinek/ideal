/*
 * ideal_agent_fnc_preInit
 *
 * Runs at the start of every mission. It tells Ideal which mission this is,
 * reports who connects and leaves, and starts the once-a-second tick that
 * tells Ideal the game loop is turning.
 *
 * Everything here belongs to the mission and ends with it: the game removes
 * mission event handlers itself.
 */

if (!isServer) exitWith {};
if (("ideal_agent" callExtension "version") isEqualTo "") exitWith {};

ideal_agent_nextTick = 0;
ideal_agent_tickCount = 0;
ideal_agent_rosterGen = 0;
ideal_agent_partial = "";

["mission", [missionName, worldName]] call ideal_agent_fnc_send;

addMissionEventHandler ["PlayerConnected", {
    params ["_id", "_uid", "_name", "_jip", "_owner"];
    ["event", ["connected", _uid, _name, _owner]] call ideal_agent_fnc_send;
}];

addMissionEventHandler ["PlayerDisconnected", {
    params ["_id", "_uid", "_name", "_jip", "_owner"];
    ["event", ["disconnected", _uid, _name, _owner]] call ideal_agent_fnc_send;
}];

addMissionEventHandler ["OnUserAdminStateChanged", {
    params ["_networkId", "_loggedIn", "_votedIn"];
    private _info = getUserInfo _networkId;
    if (count _info < 5) exitWith {};
    ["event", ["admin", _info select 2, _info select 4, _loggedIn, _votedIn]] call ideal_agent_fnc_send;
}];

// The server leaves the "playing" state: the mission ended, was changed, or
// the last player left a server that does not keep missions running. Ticks
// stop here on purpose, and Ideal must not take that for a frozen server.
addMissionEventHandler ["MPEnded", {
    ["event", ["mission_end"]] call ideal_agent_fnc_send;
}];

addMissionEventHandler ["EachFrame", {
    if (diag_tickTime < ideal_agent_nextTick) exitWith {};
    ideal_agent_nextTick = diag_tickTime + 1;
    call ideal_agent_fnc_tick;
}];
