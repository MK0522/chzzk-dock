cmake_minimum_required(VERSION 3.28)
project(chzzk-dock LANGUAGES CXX)

if(NOT WIN32 OR NOT CMAKE_VS_PLATFORM_NAME STREQUAL "x64")
  message(FATAL_ERROR "Use a Visual Studio x64 generator on Windows.")
endif()

find_package(libobs 33 CONFIG REQUIRED)
find_package(obs-frontend-api 33 CONFIG REQUIRED)
find_package(Qt6 6.11 REQUIRED COMPONENTS Widgets Network)

# OBS Studio 33.0.3 pins this obs-browser panel ABI. Do not use a floating master header.
set(OBS_BROWSER_PANEL_DIR "${CMAKE_CURRENT_SOURCE_DIR}/build/obs-browser-08a0ada1/panel" CACHE PATH "Path to OBS 33.0.3 browser-panel.hpp")
file(SHA256 "${OBS_BROWSER_PANEL_DIR}/browser-panel.hpp" panel_digest)
if(NOT panel_digest STREQUAL "519895569d7567b8677804f4031d96ff99fee5d1164600c48dabe15f13c4a253")
  message(FATAL_ERROR "Expected obs-browser panel header at 08a0ada1d77b7003735823ff07cf1be1fb427ac1")
endif()

file(READ "${CMAKE_CURRENT_SOURCE_DIR}/../versioninfo.json" CHZZK_VERSION_JSON)
string(JSON CHZZK_DOCK_VER_MAJOR GET "${CHZZK_VERSION_JSON}" FixedFileInfo FileVersion Major)
string(JSON CHZZK_DOCK_VER_MINOR GET "${CHZZK_VERSION_JSON}" FixedFileInfo FileVersion Minor)
string(JSON CHZZK_DOCK_VER_PATCH GET "${CHZZK_VERSION_JSON}" FixedFileInfo FileVersion Patch)
string(JSON CHZZK_DOCK_VER_BUILD GET "${CHZZK_VERSION_JSON}" FixedFileInfo FileVersion Build)
string(JSON CHZZK_DOCK_FILE_VERSION GET "${CHZZK_VERSION_JSON}" StringFileInfo FileVersion)
string(JSON CHZZK_DOCK_PRODUCT_VERSION GET "${CHZZK_VERSION_JSON}" StringFileInfo ProductVersion)
configure_file("${CMAKE_CURRENT_SOURCE_DIR}/src/version.rc.in" "${CMAKE_CURRENT_BINARY_DIR}/version.rc" @ONLY)

add_library(chzzk-dock MODULE src/plugin.cpp src/launcher.cpp src/browser.cpp src/thumbnail.cpp "${CMAKE_CURRENT_BINARY_DIR}/version.rc")
set_target_properties(chzzk-dock PROPERTIES AUTOMOC ON)
qt_add_resources(chzzk-dock "dock_icon" PREFIX "/chzzk-dock" BASE "${CMAKE_CURRENT_SOURCE_DIR}/../docs" FILES "${CMAKE_CURRENT_SOURCE_DIR}/../docs/icon.png")
target_compile_features(chzzk-dock PRIVATE cxx_std_20)
target_compile_options(chzzk-dock PRIVATE /utf-8)
target_include_directories(chzzk-dock PRIVATE "${OBS_BROWSER_PANEL_DIR}")
target_link_libraries(chzzk-dock PRIVATE OBS::libobs OBS::obs-frontend-api Qt6::Widgets Qt6::Network iphlpapi ole32 oleaut32 uuid)
