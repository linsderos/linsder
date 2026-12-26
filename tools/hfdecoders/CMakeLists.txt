cmake_minimum_required(VERSION 3.16)
project(hfdecoders C)
set(CMAKE_C_STANDARD 11)
set(CMAKE_C_STANDARD_REQUIRED ON)

add_compile_options(-O2 -Wall -Wextra -Wno-unused-parameter)

function(add_decoder name src)
  add_executable(${name} ${src} common.c)
  target_link_libraries(${name} PRIVATE m)
  install(TARGETS ${name} RUNTIME DESTINATION bin)
endfunction()

add_decoder(wefaxdecode wefax.c)
add_decoder(navtexdecode navtex.c)
add_decoder(rttydecode rtty.c)
add_decoder(cwdecode cw.c)

option(HF_BUILD_TESTS "Build self-test binary" OFF)
if(HF_BUILD_TESTS)
  add_executable(hf_selftest test_synth.c wefax.c navtex.c rtty.c cw.c common.c)
  target_compile_definitions(hf_selftest PRIVATE HF_NO_MAIN)
  target_link_libraries(hf_selftest PRIVATE m)
endif()
