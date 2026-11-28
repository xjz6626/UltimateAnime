local max_attempts = 20
local retry_interval = 0.1
local msg = require 'mp.msg'

local function value_or_unknown(value)
    if value == nil then
        return "?"
    end
    return tostring(value)
end

local function log_render_state(attempt)
    local video = mp.get_property_native("video-params")
    local osd = mp.get_property_native("osd-dimensions")
    local video_width = type(video) == "table" and video.w or nil
    local video_height = type(video) == "table" and video.h or nil
    local output_width = type(osd) == "table" and osd.w or nil
    local output_height = type(osd) == "table" and osd.h or nil

    msg.info(string.format(
        "超分诊断 attempt=%d video=%sx%s display=%sx%s vo-window=%sx%s video-area=%sx%s",
        attempt,
        value_or_unknown(video_width),
        value_or_unknown(video_height),
        type(video) == "table" and value_or_unknown(video.dw) or "?",
        type(video) == "table" and value_or_unknown(video.dh) or "?",
        value_or_unknown(output_width),
        value_or_unknown(output_height),
        type(osd) == "table" and value_or_unknown(output_width and output_width - (osd.ml or 0) - (osd.mr or 0)) or "?",
        type(osd) == "table" and value_or_unknown(output_height and output_height - (osd.mt or 0) - (osd.mb or 0)) or "?"
    ))

    local passes = mp.get_property_native("vo-passes")
    if type(passes) ~= "table" then
        msg.info("超分诊断 vo-passes 不可用")
        return
    end

    for _, pass_type in ipairs({"fresh", "redraw"}) do
        local pass_list = passes[pass_type]
        if type(pass_list) ~= "table" then
            msg.info("超分诊断 vo-passes." .. pass_type .. " 不可用")
        elseif #pass_list == 0 then
            msg.info("超分诊断 vo-passes." .. pass_type .. " 为空")
        else
            for index, pass in ipairs(pass_list) do
                local description = type(pass) == "table" and pass.desc or nil
                msg.info(string.format("超分诊断 vo-passes.%s[%d]=%s", pass_type, index - 1, value_or_unknown(description)))
            end
        end
    end
end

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
        else
            msg.warn("超分诊断未获得 video-params")
        end
        return
    end

    if attempt == 1 or attempt == max_attempts then
        log_render_state(attempt)
    end

    local passes = fresh_passes()
    if passes then
        for _, pass in ipairs(passes) do
            if type(pass.desc) == "string" and pass.desc:find("ArtCNN C4F32", 1, true) then
                msg.info("超分诊断结果=已触发 ArtCNN C4F32")
                mp.osd_message("AI 超分已触发 · ArtCNN C4F32", 4)
                return
            end
        end
        msg.info("超分诊断结果=fresh 渲染通道中没有 ArtCNN C4F32")
        mp.osd_message("AI 超分未触发", 4)
        return
    end

    if attempt < max_attempts then
        mp.add_timeout(retry_interval, function() check_upscaling(attempt + 1) end)
        return
    end

    msg.warn("超分诊断无法读取 fresh 渲染通道")
    mp.osd_message("暂无法检测 AI 超分状态", 4)
end

mp.register_event("file-loaded", function()
    msg.info("超分诊断脚本已加载，开始等待视频渲染属性")
    mp.add_timeout(0.25, function() check_upscaling(1) end)
end)
