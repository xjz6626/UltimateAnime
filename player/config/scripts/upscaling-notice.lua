local max_attempts = 20
local retry_interval = 0.1

local function fresh_passes()
    local passes = mp.get_property_native("vo-passes")
    if type(passes) ~= "table" or type(passes.fresh) ~= "table" or #passes.fresh == 0 then
        return nil
    end
    return passes.fresh
end

local function check_upscaling(attempt)
    if not mp.get_property_native("video-params") then
        if attempt < max_attempts then
            mp.add_timeout(retry_interval, function() check_upscaling(attempt + 1) end)
        end
        return
    end

    local passes = fresh_passes()
    if passes then
        for _, pass in ipairs(passes) do
            if type(pass.desc) == "string" and pass.desc:find("ArtCNN C4F32", 1, true) then
                mp.osd_message("AI 超分已触发 · ArtCNN C4F32", 4)
                return
            end
        end
        mp.osd_message("AI 超分未触发", 4)
        return
    end

    if attempt < max_attempts then
        mp.add_timeout(retry_interval, function() check_upscaling(attempt + 1) end)
        return
    end

    mp.osd_message("暂无法检测 AI 超分状态", 4)
end

mp.register_event("file-loaded", function()
    mp.add_timeout(0.25, function() check_upscaling(1) end)
end)
