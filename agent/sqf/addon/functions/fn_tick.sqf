/*
 * ideal_agent_fnc_tick
 *
 * Once a second while a mission runs: a sign of life from the game loop, with
 * the numbers Ideal shows. Every half minute also the mission and the full
 * list of who is connected, because Ideal may have been restarted and know
 * neither. Then whatever Ideal has asked for is fetched and carried out.
 */

ideal_agent_tickCount = ideal_agent_tickCount + 1;

// Everyone who is connected, in a slot or still in the lobby. The headless
// clients among them are counted apart.
private _users = (allUsers apply { getUserInfo _x }) select { count _x > 8 };
private _headless = { _x select 7 } count _users;

["tick", [
    diag_fps,
    diag_fpsMin,
    (count _users) - _headless,
    _headless,
    count allUnits,
    time
]] call ideal_agent_fnc_send;

if (ideal_agent_tickCount % 30 == 1) then {
    ["mission", [missionName, worldName]] call ideal_agent_fnc_send;
    _users call ideal_agent_fnc_roster;
};

call ideal_agent_fnc_poll;
