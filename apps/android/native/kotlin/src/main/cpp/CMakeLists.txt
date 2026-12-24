cmake_minimum_required(VERSION 3.22.1)
project(callosum_mascot C)

add_library(callosum_mascot SHARED mascot_jni.c)
target_link_libraries(callosum_mascot dl log)
target_link_options(callosum_mascot PRIVATE "-Wl,-z,max-page-size=16384")
