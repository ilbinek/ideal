// IDEAL server agent: the script half of the add-on Ideal loads into the
// servers it runs (as a -serverMod, so clients never see or need it). It
// reports to Ideal through the extension library that lies next to this
// add-on, and does what Ideal asks through the same.
//
// Ideal packs this folder into ideal_agent.pbo each time it provisions a
// server; the file here is the source.

class CfgPatches {
    class ideal_agent {
        name = "IDEAL server agent";
        author = "IDEAL";
        url = "";
        units[] = {};
        weapons[] = {};
        requiredVersion = 2.06;
        requiredAddons[] = {"A3_Functions_F"};
    };
};

class CfgFunctions {
    class ideal_agent {
        class main {
            file = "\ideal_agent\functions";
            // Runs once when the server process has loaded its add-ons,
            // before any mission.
            class preStart {
                preStart = 1;
            };
        };
    };
};
