cmake_minimum_required(VERSION 3.16)
project(whatsut VERSION 0.1.7 LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_AUTOMOC ON)
set(CMAKE_AUTORCC ON)

find_package(Qt5 REQUIRED COMPONENTS
    Core
    Gui
    Network
    Qml
    Quick
)

add_executable(whatsut
    ui/main.cpp
    ui/ipc_bridge.h
    ui/ipc_bridge.cpp
    ui/translation_manager.h
    ui/translation_manager.cpp
    qml.qrc
)

target_link_libraries(whatsut PRIVATE
    Qt5::Core
    Qt5::Gui
    Qt5::Network
    Qt5::Qml
    Qt5::Quick
)

add_executable(push-helper
    push/push_helper.cpp
)

if(DEFINED ENV{ARCH})
    set(CLICK_ARCH "$ENV{ARCH}")
else()
    set(CLICK_ARCH "arm64")
endif()

if(DEFINED ENV{CLICK_FRAMEWORK})
    set(CLICK_FRAMEWORK "$ENV{CLICK_FRAMEWORK}")
else()
    set(CLICK_FRAMEWORK "ubuntu-sdk-20.04")
endif()

configure_file(
    ${CMAKE_CURRENT_SOURCE_DIR}/manifest.json.in
    ${CMAKE_CURRENT_BINARY_DIR}/manifest.json
    @ONLY
)

install(TARGETS whatsut RUNTIME DESTINATION bin)
install(FILES ${CMAKE_CURRENT_BINARY_DIR}/manifest.json DESTINATION .)
install(FILES whatsut.apparmor DESTINATION .)
install(FILES whatsut.desktop DESTINATION .)
install(FILES assets/logo.svg DESTINATION assets)
install(DIRECTORY qml/ DESTINATION qml)
install(DIRECTORY i18n/ DESTINATION i18n)
install(FILES push/push.json push/push-apparmor.json DESTINATION push)
install(TARGETS push-helper RUNTIME DESTINATION push)
