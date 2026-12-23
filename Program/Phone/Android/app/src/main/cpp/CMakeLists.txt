cmake_minimum_required(VERSION 3.22)
project(swifterp_stock LANGUAGES CXX)

add_library(swifterp_stock SHARED quantity.cpp)
target_compile_features(swifterp_stock PRIVATE cxx_std_17)
target_compile_options(swifterp_stock PRIVATE -Wall -Wextra -Werror)
