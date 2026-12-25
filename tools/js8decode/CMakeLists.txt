cmake_minimum_required(VERSION 3.20)
project(js8decode CXX C)
set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

# Point GFSK8_DIR at a checkout of github.com/jfrancis42/gfsk8-modem-clean
if(NOT GFSK8_DIR)
  message(FATAL_ERROR "pass -DGFSK8_DIR=/path/to/gfsk8-modem-clean")
endif()

add_subdirectory(${GFSK8_DIR} gfsk8 EXCLUDE_FROM_ALL)

add_executable(js8decode js8decode.cpp)
target_include_directories(js8decode PRIVATE ${GFSK8_DIR}/tests ${GFSK8_DIR}/vendor)
target_link_libraries(js8decode PRIVATE gfsk8modem)
install(TARGETS js8decode RUNTIME DESTINATION bin)
